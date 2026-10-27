package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/akrck02/LLM-CP/chat/conversation"
	"github.com/akrck02/LLM-CP/protocol"
)

// reconnectDelay is how long the relay waits before watching the hub again after losing it.
const reconnectDelay = 2 * time.Second

// pageRoom is how many messages a page can fall behind before the relay lets it go; the page
// reconnects and gets everything again.
const pageRoom = 512

// relay keeps every message the hub published and hands each new one to every open page.
type relay struct {
	mutex    sync.Mutex
	messages []conversation.Message
	pages    map[chan conversation.Message]bool
}

func newRelay() *relay {
	return &relay{pages: map[chan conversation.Message]bool{}}
}

// followHub watches the hub for as long as the program runs, coming back when the hub restarts.
func (relay *relay) followHub(socket string) {
	for {
		err := relay.watch(socket)
		slog.Warn("lost the hub; trying again", "socket", socket, "error", err)
		time.Sleep(reconnectDelay)
	}
}

// watch reads the hub's stream until it ends. A restarted hub numbers its messages from 1 again,
// so what was kept is forgotten when the stream starts.
func (relay *relay) watch(socket string) error {
	connection, err := grpc.NewClient("unix://"+socket, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return err
	}
	defer connection.Close()
	stream, err := protocol.NewHubClient(connection).Watch(context.Background(), &protocol.WatchRequest{Past: true})
	if err != nil {
		return err
	}
	first := true
	for {
		message, err := stream.Recv()
		if err != nil {
			return err
		}
		if first {
			relay.forget()
			first = false
		}
		relay.publish(conversation.Message{
			Number: message.Number, Topic: message.Topic, From: message.From, Text: message.Text,
			Published: time.Unix(message.Published, 0),
		})
	}
}

// forget drops what was kept, for a hub that started again.
func (relay *relay) forget() {
	relay.mutex.Lock()
	defer relay.mutex.Unlock()
	relay.messages = nil
}

// publish keeps a message and hands it to every page that has room for it.
func (relay *relay) publish(message conversation.Message) {
	relay.mutex.Lock()
	defer relay.mutex.Unlock()
	relay.messages = append(relay.messages, message)
	for page := range relay.pages {
		select {
		case page <- message:
		default: // a page this far behind is closed below and reconnects
			delete(relay.pages, page)
			close(page)
		}
	}
}

// join gives a new page everything kept so far, and the channel where the next ones arrive.
func (relay *relay) join() ([]conversation.Message, chan conversation.Message) {
	relay.mutex.Lock()
	defer relay.mutex.Unlock()
	page := make(chan conversation.Message, pageRoom)
	relay.pages[page] = true
	return append([]conversation.Message(nil), relay.messages...), page
}

// leave forgets a page that closed.
func (relay *relay) leave(page chan conversation.Message) {
	relay.mutex.Lock()
	defer relay.mutex.Unlock()
	if relay.pages[page] {
		delete(relay.pages, page)
		close(page)
	}
}

// serveEvents streams the messages to one page as server-sent events, one JSON message each.
func (relay *relay) serveEvents(response http.ResponseWriter, request *http.Request) {
	flusher, canFlush := response.(http.Flusher)
	if !canFlush {
		http.Error(response, "streaming is not supported", http.StatusInternalServerError)
		return
	}
	response.Header().Set("Content-Type", "text/event-stream")
	response.Header().Set("Cache-Control", "no-cache")
	kept, page := relay.join()
	defer relay.leave(page)
	for _, message := range kept {
		if writeEvent(response, message) != nil {
			return
		}
	}
	flusher.Flush()
	for {
		select {
		case message, open := <-page:
			if !open || writeEvent(response, message) != nil {
				return
			}
			flusher.Flush()
		case <-request.Context().Done():
			return
		}
	}
}

// writeEvent writes one message as a server-sent event.
func writeEvent(response http.ResponseWriter, message conversation.Message) error {
	encoded, err := json.Marshal(message)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(response, "data: %s\n\n", encoded)
	return err
}
