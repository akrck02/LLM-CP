// Package hub holds the rules of llmcp in memory: which sessions have joined, which topics each
// one listens to, and which messages each listener has still to read. It knows nothing of gRPC
// or sockets; the server package carries its calls over the wire.
package hub

import (
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/akrck02/LLM-CP/internal/failure"
)

// Message is one text published to a topic, with the files it carries, if any. Numbers grow in
// publish order across all topics.
type Message struct {
	Number    uint64
	Topic     string
	From      string
	Text      string
	Published time.Time
	Files     []File
}

// Mode is how a session starts listening to a topic.
type Mode int

const (
	// OnlyNew reads only the messages published from now on.
	OnlyNew Mode = iota
	// AlsoPast reads too the messages the topic already holds.
	AlsoPast
)

// Session is what others can see of a session: its name and the topics it listens to.
type Session struct {
	Name   string
	Topics []string
}

// Hub is the meeting point of the sessions. Its methods are safe to call at the same time.
type Hub struct {
	mutex        sync.Mutex
	sessions     map[string]*session
	topics       map[string][]Message
	published    uint64
	silenceLimit time.Duration
	now          func() time.Time
	groups       map[string]*Group
	archived     map[string]bool
	kinds        map[string]Kind // the declared topics; the others are conversations
	watchers     []*Watcher
	keepPath     string // the file of the declared topics and groups; "" keeps nothing
	files        map[uint64]storedFile
	fileOrder    []uint64 // the files held, oldest first
	fileBytes    int      // what the files held weigh together
	fileRoom     int      // what they may weigh: MaximumHeldFileBytes outside tests
	filesMade    uint64   // how many files were ever published: the last one's number
}

// session is a joined session: when it was last heard of, and how far it has read each topic.
type session struct {
	lastSeen time.Time
	cursors  map[string]int // topic name → index of the first message not read yet
	arrived  chan struct{}  // signalled when a message reaches one of its topics

	typingUntil time.Time // it shows as typing until then; zero when it is not
}

// New makes an empty hub. A session silent for longer than silenceLimit is dropped; now is the
// clock, time.Now outside tests.
func New(silenceLimit time.Duration, now func() time.Time) *Hub {
	return &Hub{
		sessions:     map[string]*session{},
		topics:       map[string][]Message{},
		groups:       map[string]*Group{},
		archived:     map[string]bool{},
		kinds:        map[string]Kind{},
		silenceLimit: silenceLimit,
		now:          now,
		files:        map[uint64]storedFile{},
		fileRoom:     MaximumHeldFileBytes,
	}
}

// Join adds a session with a name, listening to its own topic and to the groups it is in.
// Messages sent to its topic while no session had the name are waiting for it; those of an
// earlier session of that name are gone.
func (hub *Hub) Join(name string) error {
	if !validName(name) {
		return failure.Wrap(InvalidName, name, nil)
	}
	hub.mutex.Lock()
	defer hub.mutex.Unlock()
	hub.dropSilentSessions()
	if _, taken := hub.sessions[name]; taken {
		return failure.Wrap(NameTaken, name, nil)
	}
	joined := &session{
		lastSeen: hub.now(),
		cursors:  map[string]int{OwnTopic(name): 0},
		arrived:  make(chan struct{}, 1),
	}
	hub.sessions[name] = joined
	hub.listenToGroups(name, joined)
	hub.stateChanged()
	return nil
}

// Leave removes a session; its name is free again.
func (hub *Hub) Leave(name string) error {
	hub.mutex.Lock()
	defer hub.mutex.Unlock()
	if _, err := hub.touch(name); err != nil {
		return err
	}
	hub.forget(name)
	hub.stateChanged()
	return nil
}

// forget removes a session and its own topic with the files sent there, so whoever takes the
// name next starts with an empty inbox. The caller holds the mutex.
func (hub *Hub) forget(name string) {
	delete(hub.sessions, name)
	delete(hub.topics, OwnTopic(name))
	hub.forgetFilesOf(OwnTopic(name))
}

// Sessions lists the sessions joined right now, by name, with the topics each one listens to.
func (hub *Hub) Sessions(asking string) ([]Session, error) {
	hub.mutex.Lock()
	defer hub.mutex.Unlock()
	if _, err := hub.touch(asking); err != nil {
		return nil, err
	}
	sessions := make([]Session, 0, len(hub.sessions))
	for name, joined := range hub.sessions {
		sessions = append(sessions, Session{Name: name, Topics: joined.topics()})
	}
	slices.SortFunc(sessions, func(first, second Session) int { return strings.Compare(first.Name, second.Name) })
	return sessions, nil
}

// Listen makes a session listen to a topic, from now on or from the topic's first message.
// Listening again to a topic changes nothing.
func (hub *Hub) Listen(name, topic string, mode Mode) error {
	if !validTopic(topic) {
		return failure.Wrap(InvalidName, topic, nil)
	}
	if strings.HasPrefix(topic, ownTopicPrefix) && topic != OwnTopic(name) {
		return failure.Wrap(TopicReserved, topic, nil)
	}
	hub.mutex.Lock()
	defer hub.mutex.Unlock()
	joined, err := hub.touch(name)
	if err != nil {
		return err
	}
	if _, listening := joined.cursors[topic]; listening {
		return nil
	}
	joined.cursors[topic] = 0
	if mode == OnlyNew {
		joined.cursors[topic] = len(hub.topics[topic])
	}
	hub.stateChanged()
	return nil
}

// Unlisten makes a session stop listening to a topic.
func (hub *Hub) Unlisten(name, topic string) error {
	hub.mutex.Lock()
	defer hub.mutex.Unlock()
	joined, err := hub.touch(name)
	if err != nil {
		return err
	}
	if _, listening := joined.cursors[topic]; !listening || topic == OwnTopic(name) {
		return failure.Wrap(NotListening, topic, nil)
	}
	delete(joined.cursors, topic)
	hub.stateChanged()
	return nil
}

// Publish adds a message to a topic, where it waits for every session listening to it. A message
// to another session's '@name' goes to their pair (see PairOf), made with the first message; the
// message it returns says where it went. Files go with it; if one is refused, the whole message is.
func (hub *Hub) Publish(from, topic, text string, attachments ...Attachment) (Message, error) {
	if !validTopic(topic) {
		return Message{}, failure.Wrap(InvalidName, topic, nil)
	}
	if strings.TrimSpace(text) == "" {
		return Message{}, EmptyMessage
	}
	if err := checkAttachments(attachments); err != nil {
		return Message{}, err
	}
	hub.mutex.Lock()
	defer hub.mutex.Unlock()
	sender, err := hub.touch(from)
	if err != nil {
		return Message{}, err
	}
	topic, pairMade := hub.pairFor(from, topic)
	if err := hub.mayPublish(from, topic); err != nil {
		return Message{}, err
	}
	newPublisher := false
	if hub.kindOf(topic) == Metrics && len(attachments) > 0 {
		return Message{}, failure.Wrap(NoFilesOnMetrics, topic, nil)
	}
	if hub.kindOf(topic) == Metrics {
		if text, err = asPoint(text, hub.now()); err != nil {
			return Message{}, err
		}
		hub.dropOlderThan(topic, hub.now().Add(-PointsKept).UnixMilli())
		newPublisher = !slices.ContainsFunc(hub.topics[topic], func(message Message) bool { return message.From == from })
	}
	typed := !sender.typingUntil.IsZero() || newPublisher
	sender.typingUntil = time.Time{} // the answer is out
	hub.published++
	message := Message{Number: hub.published, Topic: topic, From: from, Text: text, Published: hub.now(),
		Files: hub.keepFiles(topic, sender, attachments)}
	hub.topics[topic] = append(hub.topics[topic], message)
	hub.wakeListeners(topic, from)
	hub.tellWatchers(message)
	if typed || pairMade {
		hub.stateChanged()
	}
	if pairMade {
		return message, hub.keep() // the message is out either way
	}
	return message, nil
}

// wakeListeners tells every session listening to a topic, except the sender, that a message came.
func (hub *Hub) wakeListeners(topic, from string) {
	for name, joined := range hub.sessions {
		if _, listening := joined.cursors[topic]; !listening || name == from {
			continue
		}
		select {
		case joined.arrived <- struct{}{}:
		default: // it has been told already and has not read yet
		}
	}
}

// touch finds a joined session and marks it as heard of now. The caller holds the mutex.
func (hub *Hub) touch(name string) (*session, error) {
	hub.dropSilentSessions()
	joined, found := hub.sessions[name]
	if !found {
		return nil, failure.Wrap(SessionNotFound, name, nil)
	}
	joined.lastSeen = hub.now()
	return joined, nil
}

// dropSilentSessions removes the sessions not heard of for longer than the silence limit, so a
// session that ended without leaving frees its name. The caller holds the mutex.
func (hub *Hub) dropSilentSessions() {
	now := hub.now()
	dropped := false
	for name, joined := range hub.sessions {
		if now.Sub(joined.lastSeen) > hub.silenceLimit {
			hub.forget(name)
			dropped = true
		}
	}
	if dropped {
		hub.stateChanged()
	}
}
