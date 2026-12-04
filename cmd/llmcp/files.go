package main

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"

	"google.golang.org/grpc"

	"github.com/akrck02/LLM-CP/hub"
	"github.com/akrck02/LLM-CP/internal/failure"
	"github.com/akrck02/LLM-CP/protocol"
	"github.com/akrck02/LLM-CP/server"
)

// savedFileMode lets only the user read and write a saved file, as the hub's socket does.
const savedFileMode os.FileMode = 0o600

// attachmentsOf reads the files given with --file, to publish with a message. A file the hub
// would refuse is refused here first, before it is read whole into memory.
func attachmentsOf(paths []string) ([]*protocol.Attachment, error) {
	attachments := make([]*protocol.Attachment, 0, len(paths))
	for _, path := range paths {
		information, err := os.Stat(path)
		if err != nil {
			return nil, failure.Wrap(FileNotRead, path, err)
		}
		if information.Size() > hub.MaximumFileBytes {
			return nil, failure.Wrap(hub.FileTooBig, path, nil)
		}
		if !hub.ValidFileName(filepath.Base(path)) {
			return nil, failure.Wrap(hub.FileNameInvalid, path, nil)
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return nil, failure.Wrap(FileNotRead, path, err)
		}
		attachments = append(attachments, &protocol.Attachment{Name: filepath.Base(path), Content: content})
	}
	return attachments, nil
}

// save writes the file whose number is in the arguments into the folder given with --to, or the
// current one.
func save(sent call) error {
	if err := sent.given.requireArguments(1); err != nil {
		return err
	}
	number, err := strconv.ParseUint(sent.given.arguments[0], 10, 64)
	if err != nil {
		return failure.Wrap(BadOption, "a file's number, as `llmcp save 7`", err)
	}
	asked := &protocol.FileRequest{Session: sent.session, Number: number}
	file, err := sent.client.Save(sent.request, asked, grpc.MaxCallRecvMsgSize(server.LargestMessage))
	if err != nil {
		return err
	}
	path, err := saveTo(sent.given.folder, file.Name, file.Content)
	if err != nil {
		return err
	}
	return sent.answer.done("saved " + path)
}

// saveTo writes a file into a folder under its own name, never over a file already there, and
// gives where it went. A name with a folder in it is refused, so nothing lands outside the folder;
// a file that could not be written whole is removed, so it is not taken for the one sent.
func saveTo(folder, name string, content []byte) (string, error) {
	if name != filepath.Base(name) || name == "." || name == ".." {
		return "", failure.Wrap(FileNotWritten, name, nil)
	}
	path := filepath.Join(folder, name)
	written, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, savedFileMode)
	if errors.Is(err, os.ErrExist) {
		return "", failure.Wrap(FileExists, path, nil)
	}
	if err != nil {
		return "", failure.Wrap(FileNotWritten, path, err)
	}
	_, err = written.Write(content)
	if closeErr := written.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(path) // the write error is the one worth reporting; this only tidies up
		return "", failure.Wrap(FileNotWritten, path, err)
	}
	return path, nil
}
