//go:build js && wasm

package main

import (
	"encoding/json"
	"log/slog"
	"syscall/js"

	ui "github.com/akrck02/go-ui"
	"github.com/akrck02/go-ui/window"

	"github.com/akrck02/LLM-CP/chat/conversation"
)

// link is what the page keeps of its own: whether the browser's history holds an entry for the open
// chat, so the browser's back (a swipe on a phone) returns to the list.
type link struct {
	inHistory bool
}

// startLink starts listening as soon as the program starts: the page asked the name already.
func (chat *screen) startLink() {
	chat.me = pageName()
	listenToEvents("events", chat.receive, chat.connected)
	js.Global().Call("addEventListener", "popstate", js.FuncOf(func(js.Value, []js.Value) any {
		chat.mutex.Lock()
		chat.link.inHistory, chat.showingList = false, true
		chat.mutex.Unlock()
		window.Wake()
		return nil
	}))
}

// darkQuery is the media query that matches while the browser's theme is dark.
const darkQuery = "(prefers-color-scheme: dark)"

// followSystemTheme takes the browser's theme now, and again each time it changes.
func (chat *screen) followSystemTheme() {
	query := js.Global().Call("matchMedia", darkQuery)
	chat.setDark(query.Get("matches").Bool())
	query.Call("addEventListener", "change", js.FuncOf(func(_ js.Value, arguments []js.Value) any {
		chat.setDark(arguments[0].Get("matches").Bool())
		window.Wake()
		return nil
	}))
}

// drawSetup draws nothing in a page: there is nothing to set up.
func (chat *screen) drawSetup(*ui.Context) bool { return false }

// composer draws nothing in a page: the page's own bar, under the canvas, writes (see index.html).
func (chat *screen) composer(*ui.Context) {}

// afterFrame shows the page's bar to write when a chat is on screen, and tells it which.
func (chat *screen) afterFrame(narrow bool) {
	topic := chat.open
	if narrow && chat.showingList {
		topic = ""
	}
	chat.followInHistory(narrow && !chat.showingList)
	if topic != chat.writingTo {
		chat.writingTo = topic
		writeTo(topic)
	}
}

// listenToEvents opens the browser's EventSource on a path and hands each message to receive.
// The browser reconnects by itself when the server goes away; connected says when it is on or off.
func listenToEvents(path string, receive func(conversation.Message), connected func(bool)) {
	source := js.Global().Get("EventSource").New(path)
	source.Call("addEventListener", "message", js.FuncOf(func(_ js.Value, arguments []js.Value) any {
		var message conversation.Message
		if err := json.Unmarshal([]byte(arguments[0].Get("data").String()), &message); err != nil {
			slog.Warn("an event that is not a message", "error", err)
			return nil
		}
		receive(message)
		return nil
	}))
	source.Call("addEventListener", "open", js.FuncOf(func(js.Value, []js.Value) any {
		connected(true)
		return nil
	}))
	source.Call("addEventListener", "error", js.FuncOf(func(js.Value, []js.Value) any {
		slog.Warn("the server's events stopped; the browser tries again", "state", source.Get("readyState").Int())
		connected(false)
		return nil
	}))
}

// pageName is the name the page writes as, which it asked for before the program started.
func pageName() string {
	name := js.Global().Get("llmcpName")
	if name.Type() != js.TypeString {
		return ""
	}
	return name.String()
}

// writeTo shows the page's bar to write in the chat of a topic, or hides it for "".
func writeTo(topic string) {
	js.Global().Call("llmcpWriteTo", topic)
}

// followInHistory adds a history entry when a chat opens over the list, and takes it away when the
// page's own back button closes it, so the browser's back and the page's agree.
func (chat *screen) followInHistory(chatOverList bool) {
	if chatOverList == chat.link.inHistory {
		return
	}
	chat.link.inHistory = chatOverList
	history := js.Global().Get("history")
	if chatOverList {
		history.Call("pushState", "chat", "")
		return
	}
	history.Call("back")
}
