//go:build !js

package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/akrck02/go-renderer/draw2d"
	ui "github.com/akrck02/go-ui"
	"github.com/akrck02/go-ui/window"

	"github.com/akrck02/LLM-CP/chat/conversation"
)

// reconnectDelay is how long the app waits before asking the server again after losing it.
const reconnectDelay = 2 * time.Second

// eventPrefix starts each line of a server-sent event that carries a message.
const eventPrefix = "data: "

// link is what an app needs to reach llmcp-chat: its address, the person's name, and what they
// are writing.
type link struct {
	server string // like http://192.168.1.10:8090
	name   string
	ready  bool
	draft  string
	failed string // why the last message could not be sent, shown until the next one
}

// followSystemTheme takes the system's theme when the app starts. It is not asked again in every
// frame: on the desktop, asking runs a command.
func (chat *screen) followSystemTheme() {
	chat.setDark(window.SystemPrefersDark())
}

// startLink waits for the person to say where the server is: drawSetup asks.
func (chat *screen) startLink() {}

// drawSetup asks for the server's address and the person's name until both are given, and then
// starts listening. It tells whether it drew, so nothing else is drawn under it.
func (chat *screen) drawSetup(context *ui.Context) bool {
	if chat.link.ready {
		return false
	}
	theme := context.Theme
	pane := ui.Look{Fill: theme.Surface, Radius: paneRadius}
	context.Box(ui.Layout{Width: ui.Grow(), Height: ui.Grow(), AlignX: ui.Center, AlignY: ui.Center}, func() {
		context.Frame(ui.Layout{Direction: ui.Vertical, Width: ui.Fixed(setupWidth), Padding: ui.Pad(24), Gap: 12}, pane, func() {
			context.Text("LLM-CP", ui.TextStyle{Size: theme.HeadingSize, Weight: draw2d.Bold})
			context.Text("Where llmcp-chat runs, and your name.", ui.TextStyle{Color: theme.InkSoft})
			context.TextFieldWith("server", &chat.link.server, ui.TextFieldOptions{Placeholder: "http://192.168.1.10:8090"})
			submitted := context.EntryField("name", &chat.link.name, ui.TextFieldOptions{Placeholder: "Your name"})
			if (context.PrimaryButton("Connect") || submitted) && chat.link.server != "" && chat.link.name != "" {
				chat.connect()
			}
		})
	})
	return true
}

// connect starts listening to the server the person gave.
func (chat *screen) connect() {
	chat.link.server = strings.TrimRight(strings.TrimSpace(chat.link.server), "/")
	if !strings.Contains(chat.link.server, "://") {
		chat.link.server = "http://" + chat.link.server
	}
	chat.me, chat.link.ready = strings.TrimSpace(chat.link.name), true
	go chat.followServer(chat.link.server + "/events")
}

// composer is the bar to write in the open chat, under its messages.
func (chat *screen) composer(context *ui.Context) {
	theme := context.Theme
	context.Box(ui.Layout{Direction: ui.Vertical, Width: ui.Grow(), Padding: ui.PadXY(12, 10), Gap: 6}, func() {
		if chat.link.failed != "" {
			context.Text(chat.link.failed, ui.TextStyle{Size: theme.SmallTextSize, Color: theme.Danger})
		}
		context.Box(ui.Layout{Width: ui.Grow(), Gap: 8, AlignY: ui.Center}, func() {
			submitted := context.EntryField("draft", &chat.link.draft, ui.TextFieldOptions{Placeholder: "Message " + chat.open})
			if context.PrimaryIconButton("send", "") || submitted {
				chat.send()
			}
		})
	})
}

// send publishes the draft to the open chat, away from the frame, and empties it.
func (chat *screen) send() {
	text := strings.TrimSpace(chat.link.draft)
	if text == "" {
		return
	}
	chat.link.draft, chat.link.failed = "", ""
	body, err := json.Marshal(map[string]string{"as": chat.me, "topic": chat.open, "text": text})
	if err != nil {
		chat.link.failed = err.Error()
		return
	}
	address := chat.link.server + "/publish"
	go func() {
		failed := post(address, body)
		chat.mutex.Lock()
		chat.link.failed = failed
		chat.mutex.Unlock()
		window.Wake()
	}()
}

// post sends a message to the server; it gives why it failed, or "".
func post(address string, body []byte) string {
	response, err := http.Post(address, "application/json", bytes.NewReader(body))
	if err != nil {
		return "Not sent: " + err.Error()
	}
	defer response.Body.Close()
	if response.StatusCode >= http.StatusBadRequest {
		answer, _ := io.ReadAll(response.Body) // the status alone says enough if this fails
		return "Not sent: " + strings.TrimSpace(string(answer))
	}
	return ""
}

// afterFrame has nothing to do in an app: its bar is drawn with the chat.
func (chat *screen) afterFrame(bool) {}

// followServer reads the server's events for as long as the app runs, coming back when it is lost.
func (chat *screen) followServer(address string) {
	for {
		err := chat.readEvents(address)
		chat.connected(false)
		slog.Warn("lost the chat server; trying again", "address", address, "error", err)
		time.Sleep(reconnectDelay)
	}
}

// readEvents reads one stream of server-sent events, one message per "data:" line.
func (chat *screen) readEvents(address string) error {
	response, err := http.Get(address)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	chat.connected(true)
	lines := bufio.NewScanner(response.Body)
	lines.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for lines.Scan() {
		data, isData := strings.CutPrefix(lines.Text(), eventPrefix)
		if !isData {
			continue
		}
		var message conversation.Message
		if err := json.Unmarshal([]byte(data), &message); err != nil {
			slog.Warn("an event that is not a message", "error", err)
			continue
		}
		chat.receive(message)
	}
	return lines.Err()
}
