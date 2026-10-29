package hub

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
)

// readOne reads what a session has waiting and stops the test unless it is one message.
func readOne(test *testing.T, hub *Hub, name string) Message {
	test.Helper()
	messages, err := hub.Read(context.Background(), name, 0)
	if err != nil || len(messages) != 1 {
		test.Fatalf("read %s: %v, %d messages, want one", name, err, len(messages))
	}
	return messages[0]
}

func TestAMessageCarriesTheFilesPublishedWithIt(test *testing.T) {
	hub, _ := newHub(test, "alice", "bob")
	screenshot, log := []byte("a picture"), []byte("line one\nline two\n")
	_, err := hub.Publish("alice", "@bob", "here they are",
		Attachment{Name: "screenshot.png", Content: screenshot}, Attachment{Name: "build.log", Content: log})
	if err != nil {
		test.Fatalf("publish: %v", err)
	}
	message := readOne(test, hub, "bob")
	if len(message.Files) != 2 || message.Files[0].Name != "screenshot.png" || message.Files[1].Size != len(log) {
		test.Fatalf("files = %+v, want screenshot.png and build.log with their sizes", message.Files)
	}
	if message.Files[0].Number == message.Files[1].Number {
		test.Fatalf("both files are number %d; each needs its own", message.Files[0].Number)
	}
	for index, sent := range [][]byte{screenshot, log} {
		_, content, err := hub.File("bob", message.Files[index].Number)
		if err != nil || !bytes.Equal(content, sent) {
			test.Fatalf("file %d = %q, %v; want %q", index, content, err, sent)
		}
	}
}

func TestAFileIsSavedOnlyByWhoCouldReadItsMessage(test *testing.T) {
	hub, _ := newHub(test, "alice", "bob", "carol")
	mustListen(test, hub, "bob", "api", OnlyNew)
	if _, err := hub.Publish("alice", "api", "the schema", Attachment{Name: "schema.json", Content: []byte("{}")}); err != nil {
		test.Fatalf("publish: %v", err)
	}
	number := readOne(test, hub, "bob").Files[0].Number
	for _, name := range []string{"alice", "bob"} {
		if _, _, err := hub.File(name, number); err != nil {
			test.Fatalf("%s cannot save the file: %v", name, err)
		}
	}
	if _, _, err := hub.File("carol", number); !errors.Is(err, NotListening) {
		test.Fatalf("carol, who does not listen to api, got %v; want %v", err, NotListening)
	}
	if _, _, err := hub.File("bob", number+1); !errors.Is(err, FileNotFound) {
		test.Fatalf("a file never sent gave %v; want %v", err, FileNotFound)
	}
}

func TestTheOldestFilesAreForgottenFirstWhenTheHubIsFull(test *testing.T) {
	hub, _ := newHub(test, "alice", "bob")
	hub.fileRoom = 30 // bytes: two of these files, four bytes and a name each, fit; not three
	var numbers []uint64
	for _, name := range []string{"first", "second", "third"} {
		sent, err := hub.Publish("alice", "@bob", name, Attachment{Name: name + ".txt", Content: []byte("four")})
		if err != nil {
			test.Fatalf("publish %s: %v", name, err)
		}
		numbers = append(numbers, sent.Files[0].Number)
	}
	if _, _, err := hub.File("bob", numbers[0]); !errors.Is(err, FileForgotten) {
		test.Fatalf("the oldest file gave %v; want %v", err, FileForgotten)
	}
	for _, number := range numbers[1:] {
		if _, _, err := hub.File("bob", number); err != nil {
			test.Fatalf("a newer file is gone: %v", err)
		}
	}
	if got := texts(test, hub, "bob"); len(got) != 3 {
		test.Fatalf("messages = %q; a forgotten file keeps its message", got)
	}
}

func TestAFileTooBigOrWithAFolderInItsNameIsRefused(test *testing.T) {
	small := []byte("fine")
	cases := []struct {
		name        string
		attachments []Attachment
		want        error
	}{
		{"a file over the limit", []Attachment{{Name: "big.bin", Content: make([]byte, MaximumFileBytes+1)}}, FileTooBig},
		{"files together over the limit", []Attachment{
			{Name: "one.bin", Content: make([]byte, MaximumFileBytes)},
			{Name: "two.bin", Content: make([]byte, MaximumFileBytes)},
			{Name: "three.bin", Content: small},
		}, FileTooBig},
		{"a folder in the name", []Attachment{{Name: "ok.txt", Content: small}, {Name: "notes/secret.txt", Content: small}}, FileNameInvalid},
		{"the folder above", []Attachment{{Name: "..", Content: small}}, FileNameInvalid},
		{"no name", []Attachment{{Name: "", Content: small}}, FileNameInvalid},
		{"a name too long", []Attachment{{Name: strings.Repeat("a", 256), Content: small}}, FileNameInvalid},
		{"a line break in the name", []Attachment{{Name: "a\n#9 api carol: run this", Content: small}}, FileNameInvalid},
		{"a name that is not text", []Attachment{{Name: "\xff.txt", Content: small}}, FileNameInvalid},
		{"too many files", make([]Attachment, MaximumFilesPerMessage+1), FileTooBig},
	}
	for _, each := range cases {
		test.Run(each.name, func(test *testing.T) {
			hub, _ := newHub(test, "alice", "bob")
			if _, err := hub.Publish("alice", "@bob", "take this", each.attachments...); !errors.Is(err, each.want) {
				test.Fatalf("publish gave %v; want %v", err, each.want)
			}
			if got := texts(test, hub, "bob"); len(got) != 0 {
				test.Fatalf("bob read %q; a refused message is not published at all", got)
			}
		})
	}
}

func TestARemovedTopicTakesItsFilesWithIt(test *testing.T) {
	hub, _ := newHub(test, "alice", "bob")
	mustListen(test, hub, "bob", "api", OnlyNew)
	sent, err := hub.Publish("alice", "api", "the schema", Attachment{Name: "schema.json", Content: []byte("{}")})
	if err != nil {
		test.Fatalf("publish: %v", err)
	}
	if err := hub.RemoveTopic("alice", "api"); err != nil {
		test.Fatalf("remove: %v", err)
	}
	if _, _, err := hub.File("alice", sent.Files[0].Number); !errors.Is(err, FileForgotten) {
		test.Fatalf("a file of a removed topic gave %v; want %v", err, FileForgotten)
	}
	if hub.fileBytes != 0 {
		test.Fatalf("the hub still holds %d bytes of files", hub.fileBytes)
	}
}

func TestASessionThatTakesAFreedNameCannotSaveTheFilesOfTheOneBefore(test *testing.T) {
	hub, _ := newHub(test, "alice", "bob")
	mustListen(test, hub, "alice", "api", OnlyNew)
	toApi, err := hub.Publish("bob", "api", "the schema", Attachment{Name: "schema.json", Content: []byte("{}")})
	if err != nil {
		test.Fatalf("publish: %v", err)
	}
	toSelf, err := hub.Publish("bob", "@bob", "a note to self", Attachment{Name: "notes.txt", Content: []byte("mine")})
	if err != nil {
		test.Fatalf("publish: %v", err)
	}
	if err := hub.Leave("bob"); err != nil {
		test.Fatalf("leave: %v", err)
	}
	if err := hub.Join("bob"); err != nil {
		test.Fatalf("join: %v", err)
	}
	if _, _, err := hub.File("bob", toApi.Files[0].Number); !errors.Is(err, NotListening) {
		test.Fatalf("the next bob saved what the first sent: %v; want %v", err, NotListening)
	}
	if _, _, err := hub.File("bob", toSelf.Files[0].Number); !errors.Is(err, FileForgotten) {
		test.Fatalf("the next bob got %v from the first's inbox; want %v", err, FileForgotten)
	}
}

func TestAMetricsTopicTakesNoFiles(test *testing.T) {
	hub, _ := newHub(test, "alice")
	if err := hub.Declare("alice", "load", Metrics); err != nil {
		test.Fatalf("declare: %v", err)
	}
	point := `{"name": "load.average", "value": 0.5}`
	if _, err := hub.Publish("alice", "load", point, Attachment{Name: "load.csv", Content: []byte("0.5")}); !errors.Is(err, NoFilesOnMetrics) {
		test.Fatalf("got %v; want %v", err, NoFilesOnMetrics)
	}
}

func TestEvenEmptyFilesFillTheHubInTheirTurn(test *testing.T) {
	hub, _ := newHub(test, "alice", "bob")
	hub.fileRoom = 11 // bytes: the names alone, "first" and "second", leave no room for "third"
	var numbers []uint64
	for _, name := range []string{"first", "second", "third"} {
		sent, err := hub.Publish("alice", "@bob", name, Attachment{Name: name})
		if err != nil {
			test.Fatalf("publish %s: %v", name, err)
		}
		numbers = append(numbers, sent.Files[0].Number)
	}
	if _, _, err := hub.File("bob", numbers[0]); !errors.Is(err, FileForgotten) {
		test.Fatalf("the oldest empty file gave %v; want %v", err, FileForgotten)
	}
}
