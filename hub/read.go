package hub

import (
	"cmp"
	"context"
	"slices"
	"time"
)

// Read gives a session the messages waiting in the topics it listens to, oldest first, and marks
// them as read. Its own messages are skipped. If none is waiting, it waits up to the given time
// for one to arrive; a wait of zero returns at once.
func (hub *Hub) Read(request context.Context, name string, wait time.Duration) ([]Message, error) {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	var waitingOn *session // the session this read waits for, counted while it does
	defer func() {
		if waitingOn != nil {
			hub.stopWaiting(waitingOn)
		}
	}()
	for {
		messages, joined, err := hub.takeWaiting(name)
		if err != nil || len(messages) > 0 || wait <= 0 {
			return messages, err
		}
		if waitingOn == nil {
			hub.startWaiting(joined)
			waitingOn = joined
		}
		select {
		case <-joined.arrived: // read again: the wake-up may be stale, or another read took the message
		case <-timer.C:
			return nil, nil
		case <-request.Done():
			return nil, nil
		}
	}
}

// startWaiting counts a read of a session that waits for a message: while one does, the session is
// there, however long ago it last spoke.
func (hub *Hub) startWaiting(joined *session) {
	hub.mutex.Lock()
	defer hub.mutex.Unlock()
	joined.waiting++
}

// stopWaiting counts a read that stopped waiting; a session whose wait just ended was there until
// now.
func (hub *Hub) stopWaiting(joined *session) {
	hub.mutex.Lock()
	defer hub.mutex.Unlock()
	joined.waiting--
	joined.lastSeen = hub.now()
}

// takeWaiting collects the unread messages of a session and moves its cursors past them. It also
// gives the session, whose channel tells when a new one arrives.
func (hub *Hub) takeWaiting(name string) ([]Message, *session, error) {
	hub.mutex.Lock()
	defer hub.mutex.Unlock()
	joined, err := hub.touch(name)
	if err != nil {
		return nil, nil, err
	}
	select {
	case <-joined.arrived: // what woke it is about to be read
	default:
	}
	var messages []Message
	for topic, cursor := range joined.cursors {
		held := hub.topics[topic]
		for _, message := range held[cursor:] {
			if message.From != name {
				messages = append(messages, message)
			}
		}
		joined.cursors[topic] = len(held)
	}
	slices.SortFunc(messages, func(first, second Message) int { return cmp.Compare(first.Number, second.Number) })
	return messages, joined, nil
}
