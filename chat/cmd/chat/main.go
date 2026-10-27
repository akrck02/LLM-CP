// Command chat shows the hub's topics as the chats of a messaging app, drawn with Go UI in
// Bubble 4's style and filled live from llmcp-chat's events, and lets a person write to them.
// The same program is the page llmcp-chat serves (built for WebAssembly) and a phone's app
// (built for Android, which asks for the server's address); chat/build.sh builds both.
//
// The person's messages are on the right. On a narrow screen, the list and the open chat take turns.
// It is light or dark as the system is: a page follows the browser's theme as it changes, and an
// app takes the system's when it starts.
package main

import (
	"fmt"
	"os"
	"sync"

	"github.com/akrck02/bubble"
	"github.com/akrck02/bubble/goui"
	"github.com/akrck02/go-renderer/draw2d"
	ui "github.com/akrck02/go-ui"
	"github.com/akrck02/go-ui/window"

	"github.com/akrck02/LLM-CP/chat/conversation"
)

// accent is LLM-CP's colour, the one its docs are published with.
const accent = "#00897B"

// screen is what the page shows: the chats, the one open, and whose messages are one's own.
type screen struct {
	mutex  sync.Mutex // the events arrive on another goroutine than the frames
	log    conversation.Log
	open   string
	me     string
	online bool

	showingList bool    // on a narrow screen, the list of chats instead of the open chat
	writingTo   string  // the topic the page's bar writes to, "" when it is hidden
	bubbleWidth float32 // the widest a message's bubble gets on this screen

	link link // what this platform needs to reach the server

	light, dark look
	isDark      bool // the system's theme is dark, so the chat is drawn with the dark look

	ground       *draw2d.Image // painted again only when the page changes size or theme
	groundSize   [2]int
	groundIsDark bool
}

// look is one of the chat's two looks: Bubble's design, which glass's ground is painted from, and
// Go UI's theme made from it.
type look struct {
	design bubble.Theme
	theme  ui.Theme
}

func main() {
	light, err := chatLook(bubble.ModeLight)
	if err != nil {
		fmt.Fprintln(os.Stderr, "chat:", err)
		os.Exit(1)
	}
	dark, err := chatLook(bubble.ModeDark)
	if err != nil {
		fmt.Fprintln(os.Stderr, "chat:", err)
		os.Exit(1)
	}
	chat := &screen{light: light, dark: dark, showingList: true}
	chat.followSystemTheme()
	chat.startLink()
	options := window.Options{Title: "LLM-CP chat", Canvas: "view"}
	err = window.Run(options, chat.draw)
	if err != nil {
		fmt.Fprintln(os.Stderr, "chat:", err)
		os.Exit(1)
	}
}

// chatLook is Bubble 4's paper style, light or dark, with the glass finish and LLM-CP's accent.
func chatLook(mode bubble.Mode) (look, error) {
	colour, err := bubble.ParseColor(accent)
	if err != nil {
		return look{}, err
	}
	design, err := bubble.NewTheme(bubble.Options{
		Style: bubble.StylePaper, Mode: mode, Density: bubble.DensityComfortable, Accent: colour, Glass: true,
	})
	if err != nil {
		return look{}, err
	}
	return look{design: design, theme: goui.Theme(design)}, nil
}

// currentLook is the look of the system's theme. The caller holds the mutex.
func (chat *screen) currentLook() look {
	if chat.isDark {
		return chat.dark
	}
	return chat.light
}

// setDark draws the chat with the dark look, or the light one, from the next frame on. It asks for
// no frame: before the window runs, the desktop's cannot be woken.
func (chat *screen) setDark(dark bool) {
	chat.mutex.Lock()
	chat.isDark = dark
	chat.mutex.Unlock()
}

// receive adds a message from the server and asks for a frame to show it.
func (chat *screen) receive(message conversation.Message) {
	chat.mutex.Lock()
	chat.online = true // a message that arrives is proof enough, whatever the browser said
	chat.log.Add(message)
	if chat.open == "" {
		chat.open = message.Topic
	}
	chat.mutex.Unlock()
	window.Wake()
}

// connected remembers whether the server's events are flowing, for the header to say so.
func (chat *screen) connected(online bool) {
	chat.mutex.Lock()
	chat.online = online
	chat.mutex.Unlock()
	window.Wake()
}
