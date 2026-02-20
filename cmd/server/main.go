// Signaling server: pairs two clients and relays WebRTC signaling (SDP, ICE).
// Run: go run ./cmd/server
package main

import (
	"log"
	"net/http"

	"github.com/PeremyshlevPR/rehersa-poc/internal/signaling"
	"github.com/gorilla/websocket"
)

var upgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool { return true },
}

func main() {
	srv := signaling.NewServer()
	http.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			log.Print("upgrade:", err)
			return
		}
		srv.Handle(conn)
	})
	addr := ":8080"
	log.Printf("signaling server on http://localhost%s/ws", addr)
	if err := http.ListenAndServe(addr, nil); err != nil {
		log.Fatal(err)
	}
}
