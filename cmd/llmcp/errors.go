package main

import "github.com/akrck02/LLM-CP/internal/failure"

// The codes of every error the command line makes itself.
var (
	HubNotRunning   = failure.Define("llmcp.hub-not-running", "no hub answers on the socket; start one with `llmcp hub &`")
	UnknownCommand  = failure.Define("llmcp.unknown-command", "that command does not exist; see `llmcp help`")
	MissingArgument = failure.Define("llmcp.missing-argument", "the command needs more arguments; see `llmcp help`")
	MissingSession  = failure.Define("llmcp.missing-session", "say which session you are with --session or LLMCP_SESSION")
	BadOption       = failure.Define("llmcp.bad-option", "an option is wrong; see `llmcp help`")
)

// StdinNotRead is returned when a message's text cannot be read from stdin.
var StdinNotRead = failure.Define("llmcp.stdin-not-read", "the message's text could not be read from stdin")

// The codes of errors with the files a message carries.
var (
	FileNotRead    = failure.Define("llmcp.file-not-read", "a file given with --file could not be read")
	FileExists     = failure.Define("llmcp.file-exists", "a file of that name is already there; save it to another folder with --to")
	FileNotWritten = failure.Define("llmcp.file-not-written", "the file could not be written to the folder")
)

// The codes of the hooks' way to find a session by its client (see clients.go).
var (
	ClientNotRemembered = failure.Define("llmcp.client-not-remembered", "the session's name could not be written down for its client")
	UnknownClient       = failure.Define("llmcp.unknown-client", "no session joined from that client; join first")
)
