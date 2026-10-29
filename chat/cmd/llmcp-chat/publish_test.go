package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/akrck02/LLM-CP/hub"
	"github.com/akrck02/LLM-CP/protocol"
	"github.com/akrck02/LLM-CP/server"
)

// The person at the chat is who the sessions work for: a group the sessions made among
// themselves must not stop them from writing in it.
func TestThePersonMayWriteInAGroupMadeWithoutThem(test *testing.T) {
	sender, request := startHub(test)
	err := sender.withClient(request, "organizer", func(client protocol.HubClient) error {
		_, err := client.CreateGroup(request, &protocol.GroupRequest{Session: "organizer", Group: "all", Members: []string{"organizer"}})
		return err
	})
	if err != nil {
		test.Fatal(err)
	}
	if err := sender.publish(request, written{As: "alice", Topic: "all", Text: "hello"}); err != nil {
		test.Errorf("alice could not write in the group: %v", err)
	}
}

// startHub serves a hub on a socket in a temporary folder, for the chat server to call.
func startHub(test *testing.T) (publisher, context.Context) {
	test.Helper()
	socket := filepath.Join(test.TempDir(), "llmcp.sock")
	listener, err := server.Listen(socket)
	if err != nil {
		test.Fatal(err)
	}
	hubServer := server.New(hub.New(time.Hour, time.Now))
	go hubServer.Serve(listener) // its error only says the test stopped the server
	test.Cleanup(hubServer.Stop)
	kept, err := loadSubscriptions(filepath.Join(test.TempDir(), "subscriptions.json"))
	if err != nil {
		test.Fatal(err)
	}
	return publisher{socket: socket, kept: kept}, context.Background()
}

func TestMembersCanBeAddedToAGroupAndTakenOut(test *testing.T) {
	sender, request := startHub(test)
	err := sender.withClient(request, "alice", func(client protocol.HubClient) error {
		if _, err := client.CreateGroup(request, &protocol.GroupRequest{Session: "alice", Group: "team", Members: []string{"alice", "bob"}}); err != nil {
			return err
		}
		if err := addMembers(request, client, action{As: "alice", Topic: "team", Members: []string{"carol"}}); err != nil {
			return err
		}
		if err := removeMembers(request, client, action{As: "alice", Topic: "team", Members: []string{"bob"}}); err != nil {
			return err
		}
		groups, err := client.Groups(request, &protocol.SessionRequest{Session: "alice"})
		if err != nil {
			return err
		}
		if members := groups.GetGroups()[0].GetMembers(); !slices.Equal(members, []string{"alice", "carol"}) {
			test.Errorf("the members are %v", members)
		}
		return nil
	})
	if err != nil {
		test.Fatal(err)
	}
}

// The person sends files from the page: a log, a screenshot. They must reach the session whole,
// even when they weigh far more than a message's text may.
func TestAFileWrittenInThePageReachesTheHub(test *testing.T) {
	sender, request := startHub(test)
	readBob := func() *protocol.MessageList {
		var read *protocol.MessageList
		err := sender.withClient(request, "bob", func(client protocol.HubClient) error {
			var err error
			read, err = client.Read(request, &protocol.ReadRequest{Session: "bob"})
			return err
		})
		if err != nil {
			test.Fatal(err)
		}
		return read
	}
	readBob() // bob joins before the message, to receive it
	screenshot := bytes.Repeat([]byte{7}, 1<<20)
	body, err := json.Marshal(written{As: "alice", Topic: "@bob", Text: "the bug", Files: []writtenFile{{Name: "bug.png", Content: screenshot}}})
	if err != nil {
		test.Fatal(err)
	}
	response := httptest.NewRecorder()
	sender.servePublish(response, httptest.NewRequest(http.MethodPost, "/publish", bytes.NewReader(body)))
	if response.Code != http.StatusNoContent {
		test.Fatalf("publishing answered %d: %s", response.Code, response.Body)
	}
	messages := readBob().GetMessages()
	if len(messages) != 1 || len(messages[0].Files) != 1 || messages[0].Files[0].Name != "bug.png" || messages[0].Files[0].Size != uint64(len(screenshot)) {
		test.Fatalf("bob read %v; want the message with bug.png", messages)
	}
}

// A request of several pages, which llm-center relays, fits; a longer text is refused, even with
// the room made for files.
func TestAMessagesTextStaysShort(test *testing.T) {
	sender, _ := startHub(test)
	publish := func(text string) int {
		body, err := json.Marshal(written{As: "alice", Topic: "@bob", Text: text})
		if err != nil {
			test.Fatal(err)
		}
		response := httptest.NewRecorder()
		sender.servePublish(response, httptest.NewRequest(http.MethodPost, "/publish", bytes.NewReader(body)))
		return response.Code
	}
	const severalPages = 64 << 10
	if code := publish(strings.Repeat("a", severalPages)); code != http.StatusNoContent {
		test.Fatalf("a text of 64 KiB answered %d", code)
	}
	if code := publish(strings.Repeat("a", severalPages+1)); code != http.StatusRequestEntityTooLarge {
		test.Fatalf("a longer text answered %d", code)
	}
}
