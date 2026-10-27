// Package conversation turns the stream of messages a hub publishes into chats, one per topic,
// as a messaging app shows them: the newest chat first, its messages oldest first, with how many
// are still unread. It knows nothing of the screen or the network.
package conversation

import (
	"cmp"
	"hash/fnv"
	"slices"
	"strings"
	"time"
)

// Message is one message as the hub published it.
type Message struct {
	Number    uint64    `json:"number"`
	Topic     string    `json:"topic"`
	From      string    `json:"from"`
	Text      string    `json:"text"`
	Published time.Time `json:"published"`
}

// Chat is a topic and what was said in it.
type Chat struct {
	Topic    string
	Messages []Message // oldest first
	Members  []string  // who has written here, by name
	Unread   int
}

// Last is the chat's newest message.
func (chat *Chat) Last() Message { return chat.Messages[len(chat.Messages)-1] }

// IsInbox tells whether the chat is a session's own topic, where others write to it alone.
func (chat *Chat) IsInbox() bool { return strings.HasPrefix(chat.Topic, "@") }

// Log holds every chat. The zero Log is empty and ready to use; it is not safe to use from two
// goroutines at once.
type Log struct {
	chats map[string]*Chat
	seen  map[uint64]bool
}

// Add puts a message in its chat, unread, unless it was added already.
func (log *Log) Add(message Message) {
	if log.chats == nil {
		log.chats, log.seen = map[string]*Chat{}, map[uint64]bool{}
	}
	if log.seen[message.Number] {
		return
	}
	log.seen[message.Number] = true
	chat, found := log.chats[message.Topic]
	if !found {
		chat = &Chat{Topic: message.Topic}
		log.chats[message.Topic] = chat
	}
	chat.Messages = append(chat.Messages, message)
	chat.Unread++
	if !slices.Contains(chat.Members, message.From) {
		chat.Members = append(chat.Members, message.From)
		slices.Sort(chat.Members)
	}
}

// Chats lists the chats, the one with the newest message first.
func (log *Log) Chats() []*Chat {
	chats := make([]*Chat, 0, len(log.chats))
	for _, chat := range log.chats {
		chats = append(chats, chat)
	}
	slices.SortFunc(chats, func(first, second *Chat) int {
		return cmp.Compare(second.Last().Number, first.Last().Number)
	})
	return chats
}

// Open is the chat of a topic, all its messages marked as read; nil if nobody wrote there yet.
func (log *Log) Open(topic string) *Chat {
	chat := log.chats[topic]
	if chat != nil {
		chat.Unread = 0
	}
	return chat
}

// Initials are up to two letters that stand for a name in its round picture: "go-docs" is "GD".
func Initials(name string) string {
	words := strings.FieldsFunc(strings.TrimPrefix(name, "@"), func(character rune) bool {
		return strings.ContainsRune("-_./ ", character)
	})
	initials := ""
	for _, word := range words {
		initials += strings.ToUpper(string([]rune(word)[0]))
		if len([]rune(initials)) == 2 {
			break
		}
	}
	if initials == "" {
		return "?"
	}
	return initials
}

// ColorIndex picks one of count colours for a name, always the same for the same name, so a
// session keeps its colour in every chat.
func ColorIndex(name string, count int) int {
	hash := fnv.New32a()
	hash.Write([]byte(name)) // writing to a hash never fails
	return int(hash.Sum32() % uint32(count))
}
