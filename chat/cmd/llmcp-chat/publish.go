package main

import (
	"context"
	"encoding/json"
	"net/http"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/akrck02/LLM-CP/hub"
	"github.com/akrck02/LLM-CP/protocol"
	"github.com/akrck02/LLM-CP/server"
)

// maximumMessageBytes keeps one message from the page to a reasonable size.
const maximumMessageBytes = 16 << 10

// written is a message the person writes in the page.
type written struct {
	As    string `json:"as"`
	Topic string `json:"topic"`
	Text  string `json:"text"`
}

// publisher sends what the person writes in the page to the hub, as a session of their name.
type publisher struct {
	socket string
}

// servePublish takes one message as JSON and publishes it, joining the hub first if needed.
func (sender publisher) servePublish(response http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		http.Error(response, "use POST", http.StatusMethodNotAllowed)
		return
	}
	var message written
	if err := json.NewDecoder(http.MaxBytesReader(response, request.Body, maximumMessageBytes)).Decode(&message); err != nil {
		http.Error(response, "a message is {as, topic, text}", http.StatusBadRequest)
		return
	}
	if err := sender.publish(request.Context(), message); err != nil {
		http.Error(response, err.Error(), http.StatusBadRequest)
		return
	}
	response.WriteHeader(http.StatusNoContent)
}

// publish sends a message as its writer's session. A writer not joined yet, or dropped after a
// silence, joins and tries once more.
func (sender publisher) publish(request context.Context, message written) error {
	connection, err := grpc.NewClient("unix://"+sender.socket, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return err
	}
	defer connection.Close()
	client := protocol.NewHubClient(connection)
	asked := &protocol.PublishRequest{Session: message.As, Topic: message.Topic, Text: message.Text}
	_, err = client.Publish(request, asked)
	if server.CodeName(err) != hub.SessionNotFound.Name() {
		return err
	}
	if _, err := client.Join(request, &protocol.SessionRequest{Session: message.As}); err != nil {
		return err
	}
	_, err = client.Publish(request, asked)
	return err
}
