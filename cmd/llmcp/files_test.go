package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/akrck02/LLM-CP/hub"
	"github.com/akrck02/LLM-CP/protocol"
	"github.com/akrck02/LLM-CP/server"
)

// startHub serves a hub on a socket in a temporary folder, with some sessions joined, and gives
// the socket's path.
func startHub(test *testing.T, names ...string) string {
	test.Helper()
	socket := filepath.Join(test.TempDir(), "llmcp.sock")
	listener, err := server.Listen(socket)
	if err != nil {
		test.Fatal(err)
	}
	served := server.New(hub.New(time.Hour, time.Now))
	go served.Serve(listener) // its error only says the test stopped the server
	test.Cleanup(served.Stop)
	for _, name := range names {
		mustRun(test, "join", name, "--socket", socket)
	}
	return socket
}

// mustRun runs a command as the command line would, or stops the test.
func mustRun(test *testing.T, arguments ...string) {
	test.Helper()
	if err := run(arguments); err != nil {
		test.Fatalf("llmcp %s: %v", strings.Join(arguments, " "), err)
	}
}

func TestReadNamesAMessagesFilesWithoutTheirContents(test *testing.T) {
	output := &strings.Builder{}
	withFiles := []*protocol.Message{{Number: 3, Topic: "@bob", From: "alice", Text: "the logs", Files: []*protocol.File{
		{Number: 7, Name: "build.log", Size: 512},
		{Number: 8, Name: "screenshot.png", Size: 34 << 10},
	}}}
	if err := newPrinter(output, false).messages(withFiles); err != nil {
		test.Fatal(err)
	}
	want := "#3 @bob alice: the logs\n  file 7: build.log, 512 B\n  file 8: screenshot.png, 34 KiB\n"
	if output.String() != want {
		test.Fatalf("got %q, want %q", output.String(), want)
	}
}

func TestASavedFileIsTheOneThatWasSent(test *testing.T) {
	socket := startHub(test, "alice", "bob")
	sent := []byte("line one\nline two\n")
	original := filepath.Join(test.TempDir(), "build.log")
	if err := os.WriteFile(original, sent, 0o600); err != nil {
		test.Fatal(err)
	}
	mustRun(test, "publish", "@bob", "the log", "--file", original, "--session", "alice", "--socket", socket)
	folder := test.TempDir()
	mustRun(test, "save", "1", "--to", folder, "--session", "bob", "--socket", socket)
	saved, err := os.ReadFile(filepath.Join(folder, "build.log"))
	if err != nil || !bytes.Equal(saved, sent) {
		test.Fatalf("saved %q, %v; want %q", saved, err, sent)
	}
}

func TestSavingNeverWritesOverAFile(test *testing.T) {
	folder := test.TempDir()
	existing := filepath.Join(folder, "notes.txt")
	if err := os.WriteFile(existing, []byte("mine"), 0o600); err != nil {
		test.Fatal(err)
	}
	if _, err := saveTo(folder, "notes.txt", []byte("theirs")); !errors.Is(err, FileExists) {
		test.Fatalf("got %v; want %v", err, FileExists)
	}
	if kept, _ := os.ReadFile(existing); string(kept) != "mine" {
		test.Fatalf("the file now holds %q; it was written over", kept)
	}
}

func TestAFileThatCannotBeReadOrWrittenSaysSo(test *testing.T) {
	missing := filepath.Join(test.TempDir(), "missing.log")
	if _, err := attachmentsOf([]string{missing}); !errors.Is(err, FileNotRead) {
		test.Fatalf("sending a missing file got %v; want %v", err, FileNotRead)
	}
	noFolder := filepath.Join(test.TempDir(), "no-such-folder")
	if _, err := saveTo(noFolder, "notes.txt", []byte("mine")); !errors.Is(err, FileNotWritten) {
		test.Fatalf("saving into a missing folder got %v; want %v", err, FileNotWritten)
	}
}

func TestAFileTheHubWouldRefuseIsNotSent(test *testing.T) {
	folder := test.TempDir()
	big := filepath.Join(folder, "big.bin")
	if err := os.WriteFile(big, make([]byte, hub.MaximumFileBytes+1), 0o600); err != nil {
		test.Fatal(err)
	}
	if _, err := attachmentsOf([]string{big}); !errors.Is(err, hub.FileTooBig) {
		test.Fatalf("a file over the limit got %v; want %v", err, hub.FileTooBig)
	}
	oddName := filepath.Join(folder, "\xff.txt")
	if err := os.WriteFile(oddName, []byte("fine"), 0o600); err != nil {
		test.Fatal(err)
	}
	if _, err := attachmentsOf([]string{oddName}); !errors.Is(err, hub.FileNameInvalid) {
		test.Fatalf("a name that is not text got %v; want %v", err, hub.FileNameInvalid)
	}
}
