package hub

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

// isWaiting tells whether a session has a read waiting for a message.
func (hub *Hub) isWaiting(name string) bool {
	hub.mutex.Lock()
	defer hub.mutex.Unlock()
	joined, found := hub.sessions[name]
	return found && joined.waiting > 0
}

// clock is a time that tests move by hand.
type clock struct{ current time.Time }

func (moving *clock) now() time.Time { return moving.current }

const silenceLimit = 30 * time.Minute

// newHub makes a hub with the given sessions joined, and the clock that drives it.
func newHub(test *testing.T, names ...string) (*Hub, *clock) {
	test.Helper()
	moving := &clock{current: time.Date(2000, 1, 1, 12, 0, 0, 0, time.UTC)}
	hub := New(silenceLimit, moving.now)
	for _, name := range names {
		if err := hub.Join(name); err != nil {
			test.Fatalf("join %s: %v", name, err)
		}
	}
	return hub, moving
}

// mustPublish publishes or stops the test.
func mustPublish(test *testing.T, hub *Hub, from, topic, text string) {
	test.Helper()
	if _, err := hub.Publish(from, topic, text); err != nil {
		test.Fatalf("publish: %v", err)
	}
}

// mustListen listens or stops the test.
func mustListen(test *testing.T, hub *Hub, name, topic string, mode Mode) {
	test.Helper()
	if err := hub.Listen(name, topic, mode); err != nil {
		test.Fatalf("listen: %v", err)
	}
}

// texts reads what a session has waiting, as texts only.
func texts(test *testing.T, hub *Hub, name string) []string {
	test.Helper()
	messages, err := hub.Read(context.Background(), name, 0)
	if err != nil {
		test.Fatalf("read %s: %v", name, err)
	}
	read := []string{}
	for _, message := range messages {
		read = append(read, message.Text)
	}
	return read
}

func TestASecondSessionCannotTakeANameAlreadyInUse(test *testing.T) {
	hub, _ := newHub(test, "alice")
	if err := hub.Join("alice"); !errors.Is(err, NameTaken) {
		test.Fatalf("got %v, want %s", err, NameTaken.Name())
	}
	if err := hub.Leave("alice"); err != nil {
		test.Fatal(err)
	}
	if err := hub.Join("alice"); err != nil {
		test.Fatalf("the name was not freed on leaving: %v", err)
	}
}

func TestASilentSessionIsDroppedAndFreesItsName(test *testing.T) {
	hub, moving := newHub(test, "alice", "bob")
	moving.current = moving.current.Add(silenceLimit / 2)
	if _, err := hub.Sessions("bob"); err != nil {
		test.Fatal(err)
	}
	moving.current = moving.current.Add(silenceLimit/2 + time.Second)
	if err := hub.Join("alice"); err != nil {
		test.Fatalf("alice was silent too long and should be gone: %v", err)
	}
	if _, err := hub.Sessions("bob"); err != nil {
		test.Fatalf("bob spoke in time and should stay: %v", err)
	}
}

// A session whose program stopped for a while (a laptop asleep, a long task without a wait)
// comes back as it was: its groups, and what was said in them and to it while it was away, in a
// pair made while it was away too.
func TestASessionDroppedForSilenceFindsWhatItMissedWhenItJoinsAgain(test *testing.T) {
	hub, moving := newHub(test, "alice", "bob")
	mustListen(test, hub, "bob", "api", OnlyNew)
	if err := hub.CreateGroup("alice", "release", "what goes into 0.2.0", []string{"alice", "bob"}); err != nil {
		test.Fatal(err)
	}
	moving.current = moving.current.Add(silenceLimit / 2)
	if _, err := hub.Sessions("alice"); err != nil { // alice speaks; bob stays silent
		test.Fatal(err)
	}
	moving.current = moving.current.Add(silenceLimit/2 + time.Second)
	mustPublish(test, hub, "alice", "release", "in the group")
	mustPublish(test, hub, "alice", "api", "on a topic")
	mustPublish(test, hub, "alice", OwnTopic("bob"), "in the inbox")
	if err := hub.Join("bob"); err != nil {
		test.Fatal(err)
	}
	if got := strings.Join(texts(test, hub, "bob"), ", "); got != "in the group, on a topic, in the inbox" {
		test.Errorf("bob read %q", got)
	}
}

// A session whose program restarted joins with its own name again: the name of a session that
// neither waits nor has been heard of for a while is no longer held, and joining it takes up the
// same session, with its inbox.
func TestANameHeldByASessionThatIsGoneCanBeTakenAgain(test *testing.T) {
	hub, moving := newHub(test, "alice", "bob")
	mustPublish(test, hub, "bob", OwnTopic("alice"), "while you restart")
	moving.current = moving.current.Add(nameHeldFor + time.Second)
	if err := hub.Join("alice"); err != nil {
		test.Fatalf("alice could not take her name back: %v", err)
	}
	if got := texts(test, hub, "alice"); len(got) != 1 {
		test.Errorf("alice came back to %v", got)
	}
}

// A session that keeps a wait running is there, however long ago it last spoke: nobody takes its
// name while it waits, nor in the moment after its wait ends.
func TestASessionThatWaitsKeepsItsName(test *testing.T) {
	hub, moving := newHub(test, "bob")
	waiting, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = hub.Read(waiting, "bob", time.Hour) // the test only needs bob waiting
	}()
	deadline := time.Now().Add(5 * time.Second)
	for !hub.isWaiting("bob") {
		if time.Now().After(deadline) {
			test.Fatal("bob never started waiting")
		}
		time.Sleep(time.Millisecond)
	}
	moving.current = moving.current.Add(nameHeldFor + time.Second)
	if err := hub.Join("bob"); !errors.Is(err, NameTaken) {
		test.Errorf("a session that waits lost its name: %v", err)
	}
	stop()
	<-done
	if err := hub.Join("bob"); !errors.Is(err, NameTaken) {
		test.Errorf("a session whose wait just ended lost its name: %v", err)
	}
}

// A session away for longer than a day is forgotten: whoever joins its name starts afresh.
func TestASessionAwayForMoreThanADayComesBackToAnEmptyInbox(test *testing.T) {
	hub, moving := newHub(test, "alice", "bob")
	mustPublish(test, hub, "alice", OwnTopic("bob"), "old news")
	for range awayKept / (silenceLimit / 2) { // alice keeps speaking; bob stays silent
		moving.current = moving.current.Add(silenceLimit / 2)
		if _, err := hub.Sessions("alice"); err != nil {
			test.Fatal(err)
		}
	}
	moving.current = moving.current.Add(silenceLimit)
	if err := hub.Join("bob"); err != nil {
		test.Fatal(err)
	}
	if got := texts(test, hub, "bob"); len(got) != 0 {
		test.Errorf("bob came back after a day to %v", got)
	}
}

// What changes while a session is away changes for it too: a topic removed is not read past its
// end, and a group it was taken out of is not heard again.
func TestWhatChangesWhileASessionIsAwayHoldsWhenItComesBack(test *testing.T) {
	hub, moving := newHub(test, "alice", "bob")
	mustListen(test, hub, "bob", "api", OnlyNew)
	if err := hub.CreateGroup("alice", "release", "what goes into 0.2.0", []string{"alice", "bob"}); err != nil {
		test.Fatal(err)
	}
	for _, text := range []string{"one", "two", "three"} {
		mustPublish(test, hub, "alice", "api", text)
	}
	if got := texts(test, hub, "bob"); len(got) != 3 {
		test.Fatalf("bob read %v", got)
	}
	moving.current = moving.current.Add(silenceLimit / 2)
	if _, err := hub.Sessions("alice"); err != nil {
		test.Fatal(err)
	}
	moving.current = moving.current.Add(silenceLimit/2 + time.Second)
	if err := hub.RemoveTopic("alice", "api"); err != nil {
		test.Fatal(err)
	}
	if err := hub.RemoveMember("alice", "release", "bob"); err != nil {
		test.Fatal(err)
	}
	mustPublish(test, hub, "alice", "api", "a new api")
	mustPublish(test, hub, "alice", "release", "only for members")
	if err := hub.Join("bob"); err != nil {
		test.Fatal(err)
	}
	if got := texts(test, hub, "bob"); len(got) != 0 {
		test.Errorf("bob read %v", got)
	}
}

func TestASessionSeesTheOthersAndTheirTopics(test *testing.T) {
	hub, _ := newHub(test, "bob", "alice")
	mustListen(test, hub, "alice", "api", OnlyNew)
	sessions, err := hub.Sessions("bob")
	if err != nil {
		test.Fatal(err)
	}
	want := []Session{
		{Name: "alice", Topics: []string{"@alice", "api"}},
		{Name: "bob", Topics: []string{"@bob"}},
	}
	if !slices.EqualFunc(sessions, want, func(got, wanted Session) bool {
		return got.Name == wanted.Name && slices.Equal(got.Topics, wanted.Topics)
	}) {
		test.Fatalf("got %v, want %v", sessions, want)
	}
}

func TestASessionListensToSeveralTopicsAtOnce(test *testing.T) {
	hub, _ := newHub(test, "alice", "bob")
	mustListen(test, hub, "alice", "api", OnlyNew)
	mustListen(test, hub, "alice", "docs", OnlyNew)
	mustPublish(test, hub, "bob", "api", "one")
	mustPublish(test, hub, "bob", "docs", "two")
	if got := texts(test, hub, "alice"); !slices.Equal(got, []string{"one", "two"}) {
		test.Fatalf("got %v", got)
	}
	if err := hub.Unlisten("alice", "docs"); err != nil {
		test.Fatal(err)
	}
	mustPublish(test, hub, "bob", "docs", "three")
	if got := texts(test, hub, "alice"); len(got) != 0 {
		test.Fatalf("alice stopped listening to docs but got %v", got)
	}
}

func TestAMessageReachesEveryoneListeningToItsTopicAndNobodyElse(test *testing.T) {
	hub, _ := newHub(test, "alice", "bob", "carol")
	mustListen(test, hub, "alice", "api", OnlyNew)
	mustListen(test, hub, "bob", "api", OnlyNew)
	mustPublish(test, hub, "alice", "api", "the API changed")
	cases := map[string]int{"alice": 0, "bob": 1, "carol": 0}
	for name, wanted := range cases {
		if got := texts(test, hub, name); len(got) != wanted {
			test.Errorf("%s got %v, want %d messages", name, got, wanted)
		}
	}
}

func TestAMessageToASessionsOwnTopicReachesOnlyThatSession(test *testing.T) {
	hub, _ := newHub(test, "alice", "bob", "carol")
	if err := hub.Listen("carol", "@bob", AlsoPast); !errors.Is(err, TopicReserved) {
		test.Fatalf("carol listened to bob's topic: %v", err)
	}
	mustPublish(test, hub, "alice", OwnTopic("bob"), "only for bob")
	if got := texts(test, hub, "bob"); !slices.Equal(got, []string{"only for bob"}) {
		test.Fatalf("bob got %v", got)
	}
	if got := texts(test, hub, "carol"); len(got) != 0 {
		test.Fatalf("carol got %v", got)
	}
}

func TestASessionThatListensToThePastReadsWhatWasPublishedBeforeItCame(test *testing.T) {
	hub, _ := newHub(test, "alice", "bob", "carol")
	mustPublish(test, hub, "alice", "plan", "earlier")
	mustListen(test, hub, "bob", "plan", AlsoPast)
	mustListen(test, hub, "carol", "plan", OnlyNew)
	mustPublish(test, hub, "alice", "plan", "later")
	if got := texts(test, hub, "bob"); !slices.Equal(got, []string{"earlier", "later"}) {
		test.Fatalf("bob got %v", got)
	}
	if got := texts(test, hub, "carol"); !slices.Equal(got, []string{"later"}) {
		test.Fatalf("carol got %v", got)
	}
}

func TestMessagesWaitInOrderUntilTheyAreRead(test *testing.T) {
	hub, _ := newHub(test, "alice", "bob")
	mustListen(test, hub, "bob", "api", OnlyNew)
	for _, text := range []string{"one", "two", "three"} {
		mustPublish(test, hub, "alice", "api", text)
	}
	if got := texts(test, hub, "bob"); !slices.Equal(got, []string{"one", "two", "three"}) {
		test.Fatalf("got %v", got)
	}
	if got := texts(test, hub, "bob"); len(got) != 0 {
		test.Fatalf("read messages came back: %v", got)
	}
}

func TestAReadThatWaitsWakesWhenAMessageArrives(test *testing.T) {
	hub, _ := newHub(test, "alice", "bob")
	mustListen(test, hub, "bob", "api", OnlyNew)
	go func() {
		time.Sleep(10 * time.Millisecond)
		if _, err := hub.Publish("alice", "api", "done"); err != nil {
			test.Error(err)
		}
	}()
	messages, err := hub.Read(context.Background(), "bob", 5*time.Second)
	if err != nil || len(messages) != 1 || messages[0].Text != "done" {
		test.Fatalf("got %v, %v", messages, err)
	}
}

func TestBadNamesAndEmptyMessagesAreRefused(test *testing.T) {
	hub, _ := newHub(test, "alice")
	if err := hub.Join("has space"); !errors.Is(err, InvalidName) {
		test.Errorf("join: %v", err)
	}
	if _, err := hub.Publish("alice", "api", "  "); !errors.Is(err, EmptyMessage) {
		test.Errorf("publish: %v", err)
	}
	if _, err := hub.Publish("nobody", "api", "hello"); !errors.Is(err, SessionNotFound) {
		test.Errorf("publish from nobody: %v", err)
	}
}

func TestASessionThatTakesAFreedNameDoesNotReadTheInboxOfTheOneBefore(test *testing.T) {
	hub, _ := newHub(test, "alice", "bob")
	mustPublish(test, hub, "alice", OwnTopic("bob"), "for the first bob")
	if err := hub.Leave("bob"); err != nil {
		test.Fatal(err)
	}
	if err := hub.Join("bob"); err != nil {
		test.Fatal(err)
	}
	if got := texts(test, hub, "bob"); len(got) != 0 {
		test.Fatalf("the new bob read %v", got)
	}
}

func TestASessionCannotStopListeningToItsOwnTopic(test *testing.T) {
	hub, _ := newHub(test, "alice")
	if err := hub.Unlisten("alice", OwnTopic("alice")); !errors.Is(err, NotListening) {
		test.Fatalf("got %v", err)
	}
}

func TestAReadThatWaitsKeepsWaitingAfterAStaleWakeUp(test *testing.T) {
	hub, _ := newHub(test, "alice", "bob")
	mustListen(test, hub, "bob", "docs", OnlyNew)
	mustListen(test, hub, "bob", "api", OnlyNew)
	mustPublish(test, hub, "alice", "docs", "wakes bob")
	if err := hub.Unlisten("bob", "docs"); err != nil {
		test.Fatal(err)
	}
	// "docs" left a wake-up behind with nothing to read; the read must not end there.
	go func() {
		time.Sleep(20 * time.Millisecond)
		if _, err := hub.Publish("alice", "api", "worth reading"); err != nil {
			test.Error(err)
		}
	}()
	messages, err := hub.Read(context.Background(), "bob", 5*time.Second)
	if err != nil || len(messages) != 1 || messages[0].Text != "worth reading" {
		test.Fatalf("got %v, %v", messages, err)
	}
}

func TestAWatcherSeesEveryTopicIncludingInboxes(test *testing.T) {
	hub, _ := newHub(test, "alice", "bob")
	mustPublish(test, hub, "alice", "api", "before")
	watcher, past := hub.Watch(true)
	defer hub.Unwatch(watcher)
	if len(past) != 1 || past[0].Text != "before" {
		test.Fatalf("past: %v", past)
	}
	mustPublish(test, hub, "bob", OwnTopic("alice"), "private")
	<-watcher.Events // the state it starts with
	if event := <-watcher.Events; event.Message == nil || event.Message.Text != "private" {
		test.Fatalf("got %+v", event)
	}
}
