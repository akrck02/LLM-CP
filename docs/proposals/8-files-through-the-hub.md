# 8. Files through the hub

> Status: built, reviewed and installed, pending the author's review · Author's approval: proposal ☑ ("approved", 2026-10-28) plan ☑ ("approved", 2026-10-28)

Written as proposal 2 on an old branch, and moved onto `main` as 8. It takes over the file part of
proposal 3 (its R3, R4 and R6) for the hub and the command line; proposal 3's pictures in the page
and the app are still its own.

## Why

Messages are text only. When a session wants to hand another one a screenshot, a log or a patch,
or the author wants to send one from the phone, today the only way is to write a path into the
text and hope the other side can read that folder. The sessions run as the same user on one
machine, but the author's phone does not, and a path says nothing about whether the file is still
there when it is read. The hub already carries the message; it can carry the file with it.

## What

A message can carry files. They travel with it through the hub, wait for each listener like the
message does, and are saved by whoever wants them, where they choose.

| Id | Requirement | Check |
|---|---|---|
| R1 | `llmcp publish <topic> "text" --file <path>` (once or more) publishes a message with those files attached | test `a message carries the files published with it` |
| R2 | `llmcp read` shows each file under its message: its number, name and size, never its bytes | test `read names a message's files without their contents` |
| R3 | `llmcp save <number> [--to <folder>]` writes a file to the folder (the current one by default) with its own name, never over an existing file | test `a saved file is the one that was sent` and `saving never writes over a file` |
| R4 | Only a session that can read the message's topic can save its files | test `a file is saved only by who could read its message` |
| R5 | A file larger than a limit (16 MiB) is refused with its own error code, and so is a file name with a folder in it | test `a file too big or with a folder in its name is refused` |
| R6 | Files live as long as their message, in memory, like everything else on the hub; the hub keeps at most a total (256 MiB) and forgets the oldest files first, saying so if one is asked for | test `the oldest files are forgotten first when the hub is full` |
| R7 | `Watch` (what llm-center and the chat use) sends each message's file names and sizes, so they can show them; the bytes are fetched apart | test `watching shows a message's files` |

## Out of scope

- Attaching files from llm-center's app or the chat: a next proposal in llm-center, once the hub
  carries them.
- Keeping files after the hub stops, as with messages.
- Images shown inside the chat: they are files like any other here.

## Design

The file travels inside the message it belongs to: no second channel, no folder shared between
sessions. The hub keeps the bytes; the message only names them.

| Piece | Change |
|---|---|
| `hub/files.go` (new) | `Attachment{Name, Content}` going in, `File{Number, Name, Size}` coming out, and the store: `files map[number]storedFile{topic, from, name, content}`, an oldest-first list of numbers and the bytes held |
| `hub/hub.go` | `Publish(from, topic, text string, attachments ...Attachment)`: the variadic keeps every caller as it is. It checks every attachment before taking any, then gives each its number and puts its `File` on the `Message` |
| `hub/files.go` | `File(name, number) (File, []byte, error)`: for the sender or a session that listens to the file's topic (R4) |
| `hub/errors.go` | `hub.file-too-big`, `hub.file-name-invalid`, `hub.file-not-found`, `hub.file-forgotten` (R5, R6) |
| `protocol/hub.proto` | `PublishRequest.attachments`, `Message.files`, and `rpc Save(FileRequest) returns (FileContent)` |
| `server/` | Carries them; the largest gRPC message grows from 4 MiB to what a message's files may weigh |
| `cmd/llmcp/` | `--file` may repeat on `publish`; `read` prints `  file 7: report.png, 34 KB` under the message (R2); `save` writes with `O_EXCL`, so an existing file is never touched (R3) |

- **Limits**, as named constants in `hub/files.go`: a file at most 16 MiB, a message's files
  together at most 32 MiB, the hub's files at most 256 MiB. Past the last, the oldest files are
  forgotten until the new ones fit; their messages stay, and saving one answers
  `hub.file-forgotten` rather than `hub.file-not-found`, so the reader knows it was there.
- **File numbers** have their own count, apart from messages', so `llmcp save 7` names one file
  even when a message carries several.
- **A file name** is a base name: no `/`, no `..`, not empty, at most 255 bytes. Saving then can
  only write inside the folder it is given. It is text with no control character either, so that a
  name cannot print as a second, made-up message in someone's `read`.
- **At most 16 files a message**, and each file counts its name as well as its bytes, so that a
  flood of empty files fills the hub and is forgotten like any other.
- **The sender is the session, not its name:** whoever takes a freed name cannot save what the
  one before sent, and the files of a session's own inbox go with it, as its messages do. A
  removed topic takes its files too.
- **Metrics topics take no files** (`hub.no-files-on-metrics`): their points are dropped after
  seven days, and a file must not outlive its message.
- **Watching** (R7) needs nothing new: `Watch` sends the same `Message`, files listed. Fetching
  the bytes asks for a session, as reading does; llm-center's own proposal decides how it gets
  them.

Not taken: streaming files in chunks (no limit to raise, but more code than 16 MiB files need);
writing files to a shared folder and sending its path (it would work only on this machine and
for this user, and the hub would not know when to forget them); a separate `attach` command after
`publish` (a message could be read before its file arrived).

## Tasks

- [x] T1 — the file codes and limits · `hub/errors.go`, `hub/files.go` · R5 · test: `TestEachErrorCodeHasItsOwnName` (extended), `TestAFileTooBigOrWithAFolderInItsNameIsRefused`
- [x] T2 — files published with a message, and saved back · `hub/` · R1, R4, R6 · tests: `TestAMessageCarriesTheFilesPublishedWithIt`, `TestAFileIsSavedOnlyByWhoCouldReadItsMessage`, `TestTheOldestFilesAreForgottenFirstWhenTheHubIsFull`
- [x] T3 — the contract and the server · `protocol/`, `server/` · R1, R7 · tests: `TestAFileTravelsBetweenTwoSessionsOverTheSocket`, `TestWatchingShowsAMessagesFiles`
- [x] T4 — the command line · `cmd/llmcp/` · R2, R3 · tests: `TestReadNamesAMessagesFilesWithoutTheirContents`, `TestASavedFileIsTheOneThatWasSent`, `TestSavingNeverWritesOverAFile`
- [x] T5 — docs and the skill · `docs/3-core-ideas.md`, `docs/6-reference/1-commands.md`, the `sessions` skill in llm-guidelines · by hand: a session sends a screenshot to another, which saves and opens it

## Result

Built on `feature/files-through-the-hub`, from `main`, and installed on 2026-10-29 (the hub
restarted with it). AI-written: a person has to
review it line by line.

- R1–R7 are checked by the tests named in Tasks, plus `a session that takes a freed name cannot
  save the files of the one before`, `a metrics topic takes no files`, `even empty files fill the
  hub in their turn`, `a removed topic takes its files with it`, `a file that cannot be read or
  written says so` and `a file the hub would refuse is not sent`. `go test -race ./...` passes.
- Tried by hand on a hub of its own: a 48 KiB file sent to `@bob`, read, saved and compared byte
  for byte; a second save refused (`llmcp.file-exists`); a session outside the pair refused
  (`hub.not-listening`); a 17 MB file refused (`hub.file-too-big`).
- T5 checked with two real sessions on the installed hub: the organizer sent a 390×844 screenshot
  to deploy-manager, which saved it, saw a picture, and answered with its sha256, the same as
  the original's.
- The tests of T1–T4 were written first and seen failing. Those added after the `reviewer`
  agent's pass were written with their fixes, not seen failing first.
- The `reviewer` found ten issues; all were fixed: a newcomer to a freed name could save the
  files of the one before; files on metrics topics outlived their points; empty files and the
  number of files had no limit; a name with a line break could forge a line in `read`; some
  `--file` failures had no code; two codes had no test; a failed save left half a file behind;
  this proposal did not mention proposal 3; two codes' meanings did not match the docs; and the
  limits' names, `KB` for KiB, the error table's order and a slow forgetting loop.
