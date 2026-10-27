// Command chat shows the hub's topics as the chats of a messaging app, drawn with Go UI in
// Bubble 4's style and filled live from llmcp-chat's events, and lets a person write to them.
// The same program is the page llmcp-chat serves (built for WebAssembly) and a phone's app
// (built for Android, which asks for the server's address); chat/build.sh builds both.
//
// The person's messages are on the right. On a narrow screen, the list and the open chat take turns.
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

	design     bubble.Theme  // glass's ground is painted from it
	ground     *draw2d.Image // painted again only when the page changes size
	groundSize [2]int
}

func main() {
	design, err := chatDesign()
	if err != nil {
		fmt.Fprintln(os.Stderr, "chat:", err)
		os.Exit(1)
	}
	theme := goui.Theme(design)
	chat := &screen{design: design, showingList: true}
	chat.startLink()
	options := window.Options{Title: "LLM-CP chat", Canvas: "view"}
	err = window.Run(options, func(context *ui.Context) {
		context.Theme = theme
		chat.draw(context)
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "chat:", err)
		os.Exit(1)
	}
}

// chatDesign is Bubble 4's paper style in the dark, with the glass finish and LLM-CP's accent.
func chatDesign() (bubble.Theme, error) {
	colour, err := bubble.ParseColor(accent)
	if err != nil {
		return bubble.Theme{}, err
	}
	return bubble.NewTheme(bubble.Options{
		Style: bubble.StylePaper, Mode: bubble.ModeDark, Density: bubble.DensityComfortable, Accent: colour, Glass: true,
	})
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
