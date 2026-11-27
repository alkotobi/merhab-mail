package bridge

import (
	"sync"

	"merhabmail/internal/debug"
)

type Sender interface {
	Send(event, payload string)
}

type outgoing struct {
	event   string
	payload string
}

type Emitter struct {
	sender Sender
	ch     chan outgoing
	done   chan struct{}
	once   sync.Once
}

func NewEmitter(sender Sender) *Emitter {
	e := &Emitter{
		sender: sender,
		ch:     make(chan outgoing, 128),
		done:   make(chan struct{}),
	}
	go e.loop()
	return e
}

func (e *Emitter) Send(event, payload string) {
	debug.Log("emitter", "queue event=%s bytes=%d", event, len(payload))
	select {
	case e.ch <- outgoing{event: event, payload: payload}:
	case <-e.done:
	}
}

func (e *Emitter) Close() {
	e.once.Do(func() { close(e.done) })
}

func (e *Emitter) loop() {
	for {
		select {
		case msg := <-e.ch:
			debug.Log("emitter", "deliver event=%s", msg.event)
			e.sender.Send(msg.event, msg.payload)
		case <-e.done:
			return
		}
	}
}
