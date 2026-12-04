package server

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	"github.com/akrck02/LLM-CP/hub"
	"github.com/akrck02/LLM-CP/protocol"
)

// startHub serves a new hub on a socket in a temporary folder and gives its path and a client.
func startHub(test *testing.T) (string, protocol.HubClient) {
	test.Helper()
	path := filepath.Join(test.TempDir(), "llmcp.sock")
	listener, err := Listen(path)
	if err != nil {
		test.Fatal(err)
	}
	server := New(hub.New(time.Hour, time.Now))
	go server.Serve(listener) // its error only says the test stopped the server
	test.Cleanup(server.Stop)
	connection, err := grpc.NewClient("unix://"+path, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		test.Fatal(err)
	}
	test.Cleanup(func() { connection.Close() })
	return path, protocol.NewHubClient(connection)
}

func TestTheSocketIsReadableOnlyByItsOwner(test *testing.T) {
	path, _ := startHub(test)
	information, err := os.Stat(path)
	if err != nil {
		test.Fatal(err)
	}
	if permissions := information.Mode().Perm(); permissions != ownerOnly {
		test.Fatalf("the socket has mode %v, want %v", permissions, ownerOnly)
	}
}

func TestASecondHubCannotTakeASocketInUse(test *testing.T) {
	path, _ := startHub(test)
	if _, err := Listen(path); !errors.Is(err, SocketInUse) {
		test.Fatalf("got %v, want %s", err, SocketInUse.Name())
	}
}

func TestAMessageTravelsBetweenTwoSessionsOverTheSocket(test *testing.T) {
	_, client := startHub(test)
	request := context.Background()
	for _, name := range []string{"alice", "bob"} {
		if _, err := client.Join(request, &protocol.SessionRequest{Session: name}); err != nil {
			test.Fatal(err)
		}
	}
	if _, err := client.Listen(request, &protocol.ListenRequest{Session: "bob", Topic: "api"}); err != nil {
		test.Fatal(err)
	}
	if _, err := client.Publish(request, &protocol.PublishRequest{Session: "alice", Topic: "api", Text: "hello"}); err != nil {
		test.Fatal(err)
	}
	read, err := client.Read(request, &protocol.ReadRequest{Session: "bob"})
	if err != nil || len(read.Messages) != 1 || read.Messages[0].Text != "hello" || read.Messages[0].From != "alice" {
		test.Fatalf("got %v, %v", read, err)
	}
}

func TestAnErrorArrivesWithItsCode(test *testing.T) {
	_, client := startHub(test)
	_, err := client.Read(context.Background(), &protocol.ReadRequest{Session: "nobody"})
	if name := CodeName(err); name != hub.SessionNotFound.Name() {
		test.Fatalf("the error %v carries the code %q", err, name)
	}
	if message := status.Convert(err).Message(); !strings.HasPrefix(message, hub.SessionNotFound.Name()+":") {
		test.Fatalf("the message %q does not start with its code, for a person", message)
	}
}

func TestAFileTravelsBetweenTwoSessionsOverTheSocket(test *testing.T) {
	_, client := startHub(test)
	request := context.Background()
	for _, name := range []string{"alice", "bob"} {
		if _, err := client.Join(request, &protocol.SessionRequest{Session: name}); err != nil {
			test.Fatal(err)
		}
	}
	large := make([]byte, hub.MaximumFileBytes) // far over gRPC's usual 4 MiB
	large[len(large)-1] = 7
	attachments := []*protocol.Attachment{{Name: "large.bin", Content: large}}
	if _, err := client.Publish(request, &protocol.PublishRequest{Session: "alice", Topic: "@bob", Text: "a big one", Attachments: attachments}); err != nil {
		test.Fatal(err)
	}
	read, err := client.Read(request, &protocol.ReadRequest{Session: "bob"})
	if err != nil || len(read.Messages) != 1 || len(read.Messages[0].Files) != 1 {
		test.Fatalf("got %v, %v; want one message with one file", read, err)
	}
	sent := read.Messages[0].Files[0]
	saved, err := client.Save(request, &protocol.FileRequest{Session: "bob", Number: sent.Number}, grpc.MaxCallRecvMsgSize(LargestMessage))
	if err != nil || saved.Name != "large.bin" || len(saved.Content) != len(large) || saved.Content[len(large)-1] != 7 {
		test.Fatalf("saved %q of %d bytes, %v; want large.bin as sent", saved.GetName(), len(saved.GetContent()), err)
	}
}

func TestWatchingShowsAMessagesFiles(test *testing.T) {
	_, client := startHub(test)
	request, stop := context.WithCancel(context.Background())
	defer stop()
	if _, err := client.Join(request, &protocol.SessionRequest{Session: "alice"}); err != nil {
		test.Fatal(err)
	}
	attachments := []*protocol.Attachment{{Name: "notes.txt", Content: []byte("twelve bytes")}}
	if _, err := client.Publish(request, &protocol.PublishRequest{Session: "alice", Topic: "api", Text: "notes", Attachments: attachments}); err != nil {
		test.Fatal(err)
	}
	stream, err := client.Watch(request, &protocol.WatchRequest{Past: true})
	if err != nil {
		test.Fatal(err)
	}
	for {
		event, err := stream.Recv()
		if err != nil {
			test.Fatal(err)
		}
		watched := event.GetMessage()
		if watched == nil {
			continue // a change of state, not a message
		}
		if len(watched.Files) != 1 || watched.Files[0].Name != "notes.txt" || watched.Files[0].Size != 12 {
			test.Fatalf("watched %v; want notes.txt of 12 bytes", watched)
		}
		return
	}
}
