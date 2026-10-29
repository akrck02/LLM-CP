package hub

import (
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/akrck02/LLM-CP/internal/failure"
)

// Limits on files: one file, a message's files together, and all the files the hub holds before
// it forgets the oldest, in bytes; and how many files one message carries. They keep the hub,
// which holds everything in memory, small.
const (
	MaximumFileBytes        = 16 << 20
	MaximumMessageFileBytes = 32 << 20
	MaximumHeldFileBytes    = 256 << 20
	MaximumFilesPerMessage  = 16
)

// maximumFileNameBytes is the longest file name most file systems take.
const maximumFileNameBytes = 255

// Attachment is a file published with a message: its name and what it holds.
type Attachment struct {
	Name    string
	Content []byte
}

// File is what a message says of a file it carries: its number, to save it by, its name and its
// size in bytes. Numbers grow in publish order, counted apart from the messages'.
type File struct {
	Number uint64
	Name   string
	Size   int
}

// storedFile is a file the hub holds: where it was published, by which session (the session
// itself, not its name, so whoever takes the name later is not its sender), and its contents.
type storedFile struct {
	topic, name string
	sender      *session
	content     []byte
}

// weight is what a stored file counts for in the hub's room: its contents and its name, so that
// even empty files fill the room and are forgotten in their turn.
func (stored storedFile) weight() int {
	return len(stored.content) + len(stored.name)
}

// checkAttachments refuses a message's files if they are too many, if any has a name that is not
// a file's own or is too big, or if together they are; it takes nothing, so a refused message
// leaves no file behind.
func checkAttachments(attachments []Attachment) error {
	if len(attachments) > MaximumFilesPerMessage {
		return failure.Wrap(FileTooBig, strconv.Itoa(len(attachments))+" files in one message", nil)
	}
	total := 0
	for _, each := range attachments {
		if !ValidFileName(each.Name) {
			return failure.Wrap(FileNameInvalid, strconv.Quote(each.Name), nil)
		}
		if len(each.Content) > MaximumFileBytes {
			return failure.Wrap(FileTooBig, each.Name, nil)
		}
		total += len(each.Content)
	}
	if total > MaximumMessageFileBytes {
		return failure.Wrap(FileTooBig, "the message's files together", nil)
	}
	return nil
}

// ValidFileName tells whether a name is a file's own name: no folder in it, so saving it can only
// write inside the folder it is saved to, and no control character, so printing it cannot start a
// new line that looks like another message.
func ValidFileName(name string) bool {
	if name == "" || name == "." || name == ".." || len(name) > maximumFileNameBytes || !utf8.ValidString(name) {
		return false
	}
	return !strings.ContainsAny(name, `/\`) && !strings.ContainsFunc(name, unicode.IsControl)
}

// keepFiles stores a message's files, forgetting the oldest ones if the new ones do not fit, and
// says what the message tells of them. The caller holds the mutex and checked the files.
func (hub *Hub) keepFiles(topic string, sender *session, attachments []Attachment) []File {
	if len(attachments) == 0 {
		return nil
	}
	files := make([]File, 0, len(attachments))
	for _, each := range attachments {
		stored := storedFile{topic: topic, name: each.Name, sender: sender, content: each.Content}
		hub.makeRoom(stored.weight())
		hub.filesMade++
		hub.files[hub.filesMade] = stored
		hub.fileOrder = append(hub.fileOrder, hub.filesMade)
		hub.fileBytes += stored.weight()
		files = append(files, File{Number: hub.filesMade, Name: each.Name, Size: len(each.Content)})
	}
	return files
}

// makeRoom forgets the oldest files until some more bytes fit. The caller holds the mutex.
func (hub *Hub) makeRoom(weight int) {
	for hub.fileBytes+weight > hub.fileRoom && len(hub.fileOrder) > 0 {
		oldest := hub.fileOrder[0]
		hub.fileBytes -= hub.files[oldest].weight()
		delete(hub.files, oldest)
		hub.fileOrder = hub.fileOrder[1:]
	}
}

// forgetFilesOf drops the files published to a topic, as when the topic or the inbox goes, in
// one pass over the files held. The caller holds the mutex.
func (hub *Hub) forgetFilesOf(topic string) {
	hub.fileOrder = slices.DeleteFunc(hub.fileOrder, func(number uint64) bool {
		stored := hub.files[number]
		if stored.topic != topic {
			return false
		}
		hub.fileBytes -= stored.weight()
		delete(hub.files, number)
		return true
	})
}

// File gives a session a file by its number, with its contents, if the session sent it or
// listens to the topic it was published to. The contents are the hub's own: read them only.
func (hub *Hub) File(name string, number uint64) (File, []byte, error) {
	hub.mutex.Lock()
	defer hub.mutex.Unlock()
	joined, err := hub.touch(name)
	if err != nil {
		return File{}, nil, err
	}
	stored, found := hub.files[number]
	switch {
	case !found && number > 0 && number <= hub.filesMade:
		return File{}, nil, failure.Wrap(FileForgotten, "file "+strconv.FormatUint(number, 10), nil)
	case !found:
		return File{}, nil, failure.Wrap(FileNotFound, "file "+strconv.FormatUint(number, 10), nil)
	}
	if _, listening := joined.cursors[stored.topic]; !listening && stored.sender != joined {
		return File{}, nil, failure.Wrap(NotListening, stored.topic, nil)
	}
	return File{Number: number, Name: stored.name, Size: len(stored.content)}, stored.content, nil
}
