// Command relay is a Nostr relay for browser tests. It prints its address.
package main

import (
	"context"
	"fmt"
	"log"
	"net"
	"net/http"

	"github.com/coder/websocket"

	"charshare/core/nostr/nostrtest"
)

func main() {
	relay := &nostrtest.Relay{}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("ws://%s\n", listener.Addr())
	log.Fatal(http.Serve(listener, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer c.CloseNow()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		// Sending from the relay itself would let a slow client block it.
		outgoing := make(chan []byte, 10_000)
		go func() {
			for {
				select {
				case message := <-outgoing:
					c.Write(ctx, websocket.MessageText, message)
				case <-ctx.Done():
					return
				}
			}
		}()
		session := relay.Connect(func(message []byte) { outgoing <- message })
		defer session.Close()
		for {
			_, message, err := c.Read(ctx)
			if err != nil {
				return
			}
			session.Handle(message)
		}
	})))
}
