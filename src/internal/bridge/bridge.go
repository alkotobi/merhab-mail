package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"merhabmail/internal/agent"
	"merhabmail/internal/debug"
	"merhabmail/internal/mail"
)

const defaultTimeout = 90 * time.Second
const syncTimeout = 5 * time.Minute
const fetchAllTimeout = 30 * time.Minute

type envelope struct {
	Data json.RawMessage `json:"d"`
}

func unwrap(payload string) json.RawMessage {
	var env envelope
	if err := json.Unmarshal([]byte(payload), &env); err == nil && len(env.Data) > 0 {
		return env.Data
	}
	return json.RawMessage(payload)
}

type Bridge struct {
	ctx      context.Context
	mgr      *mail.Manager
	emitter  *Emitter
	timeout  time.Duration
	fetching sync.Map
	agent    *agent.Agent
}

func New(ctx context.Context, mgr *mail.Manager, emitter *Emitter) *Bridge {
	if ctx == nil {
		ctx = context.Background()
	}
	b := &Bridge{
		ctx:     ctx,
		mgr:     mgr,
		emitter: emitter,
		timeout: defaultTimeout,
	}
	if mgr != nil {
		mgr.SetNotifier(b.notify)
	}
	return b
}

func (b *Bridge) Notify(event string, props any) {
	b.notify(event, props)
}

func (b *Bridge) NotifyChanged() {
	if b.mgr == nil {
		return
	}
	b.notifyChanged(mail.FolderKey{})
}

func (b *Bridge) AttachAgent(a *agent.Agent) {
	b.agent = a
}

func (b *Bridge) Handle(event, payload string) {
	debug.Log("bridge", "onMessage event=%s bytes=%d", event, len(payload))
	switch event {
	case "ui.ready":
		debug.Log("bridge", "ui.ready received")
		if b.mgr != nil {
			b.notify("app.ready", b.mgr.Status())
			go b.bootstrap()
		}
	case "rpc":
		var req Request
		if err := json.Unmarshal(unwrap(payload), &req); err != nil {
			debug.Log("bridge", "invalid rpc payload")
			b.send(Response{OK: false, Error: &Error{Code: "usage", Message: "invalid rpc payload"}})
			return
		}
		debug.Log("bridge", "rpc id=%s method=%s", req.ID, req.Method)
		go b.dispatch(req)
	case "debug":
		debug.Log("ui", "%s", string(unwrap(payload)))
	}
}

func (b *Bridge) bootstrap() {
	if b.mgr == nil {
		return
	}
	if err := b.mgr.Discover(b.ctx); err != nil {
		b.notify("mail.error", map[string]string{"message": err.Error()})
	}
	if folders, err := b.mgr.Folders(b.ctx); err == nil {
		b.notify("mail.folders.changed", folders)
	}
	if err := b.mgr.EnqueueAll(); err != nil {
		b.notify("mail.error", map[string]string{"message": err.Error()})
	}
}

func (b *Bridge) Refresh() {
	if b.mgr == nil {
		return
	}
	if err := b.mgr.EnqueueAll(); err != nil {
		b.notify("mail.error", map[string]string{"message": err.Error()})
	}
}

func (b *Bridge) dispatch(req Request) {
	if req.Method == MethodRefresh || req.Method == MethodFetchAll {
		resp := Response{ID: req.ID, OK: true, Result: map[string]bool{"started": true}}
		var err error
		switch req.Method {
		case MethodRefresh:
			var p FolderParams
			if parseErr := decode(req.Params, &p); parseErr != nil {
				err = parseErr
			} else if p.Mailbox == "" {
				err = b.mgr.EnqueueAll()
			} else {
				err = b.mgr.EnqueueSync(p.Key())
			}
		case MethodFetchAll:
			var p FolderParams
			if parseErr := decode(req.Params, &p); parseErr != nil {
				err = parseErr
			} else if p.Mailbox == "" {
				err = fmt.Errorf("mailbox is required")
			} else {
				fetchKey := p.AccountID + "\x00" + p.Mailbox
				if _, loaded := b.fetching.LoadOrStore(fetchKey, true); loaded {
					err = fmt.Errorf("fetch all is already running for this folder")
				} else {
					go b.runFetchAll(p, fetchKey)
				}
			}
		}
		if err != nil {
			resp = Response{ID: req.ID, OK: false, Error: &Error{Code: "error", Message: err.Error()}}
		}
		b.send(resp)
		return
	}
	if req.Method == MethodMore {
		resp := Response{ID: req.ID, OK: true}
		var p MoreParams
		err := decode(req.Params, &p)
		if err == nil {
			ctx, cancel := context.WithTimeout(b.ctx, b.timeout)
			var messages []mail.Message
			var stats mail.Stats
			messages, stats, err = b.mgr.MoreCached(ctx, p.Key(), p.Count)
			cancel()
			if err == nil {
				resp.Result = map[string]any{"messages": messages, "stats": stats}
				go b.runMore(p)
			}
		}
		if err != nil {
			resp = Response{ID: req.ID, OK: false, Error: &Error{Code: "error", Message: err.Error()}}
		}
		b.send(resp)
		return
	}
	debug.Log("dispatch", "start id=%s method=%s", req.ID, req.Method)
	ctx, cancel := context.WithTimeout(b.ctx, b.timeout)
	defer cancel()
	result, err := b.call(ctx, req.Method, req.Params)
	debug.Log("dispatch", "done id=%s method=%s ok=%t err=%v", req.ID, req.Method, err == nil, err)
	resp := Response{ID: req.ID, OK: err == nil, Result: result}
	if err != nil {
		resp.Error = &Error{Code: "error", Message: err.Error()}
	}
	b.send(resp)
}

func (b *Bridge) runMore(p MoreParams) {
	ctx, cancel := context.WithTimeout(b.ctx, syncTimeout)
	defer cancel()
	messages, err := b.mgr.Refresh(ctx, p.Key())
	if err != nil {
		b.notify("mail.error", map[string]any{
			"account_id": p.AccountID,
			"mailbox":    p.Mailbox,
			"message":    err.Error(),
		})
		return
	}
	key, err := b.mgr.Resolve(p.Key())
	if err != nil {
		return
	}
	stats, err := b.mgr.Stats(ctx, key)
	if err != nil {
		stats = mail.Stats{}
	}
	b.notify("mail.changed", map[string]any{
		"account_id": key.AccountID,
		"mailbox":    key.Mailbox,
		"count":      len(messages),
		"stats":      stats,
	})
}

func (b *Bridge) runFetchAll(p FolderParams, fetchKey string) {
	defer b.fetching.Delete(fetchKey)
	ctx, cancel := context.WithTimeout(b.ctx, fetchAllTimeout)
	defer cancel()
	if b.mgr == nil {
		return
	}
	if err := b.mgr.FetchAll(ctx, p.Key()); err != nil {
		b.notify("mail.fetch_all_progress", map[string]any{
			"account_id": p.AccountID,
			"mailbox":    p.Mailbox,
			"phase":      "complete",
			"complete":   true,
			"error":      err.Error(),
		})
	}
}

func (b *Bridge) call(ctx context.Context, method string, params json.RawMessage) (any, error) {
	handler, ok := b.handlers()[method]
	if !ok {
		return nil, fmt.Errorf("unknown method %q", method)
	}
	return handler(ctx, params)
}

func (b *Bridge) send(resp Response) {
	data, err := json.Marshal(resp)
	if err != nil {
		data = []byte(`{"ok":false,"error":{"code":"encode","message":"encode response"}}`)
	}
	debug.Log("send", "event=rpc:response bytes=%d id=%s", len(data), resp.ID)
	b.emitter.Send("rpc:response", string(data))
}

func (b *Bridge) notify(eventType string, properties any) {
	data, err := json.Marshal(Event{Type: eventType, Properties: properties})
	if err != nil {
		debug.Log("send", "encode event failed type=%s", eventType)
		return
	}
	debug.Log("send", "event=%s bytes=%d", eventType, len(data))
	b.emitter.Send("event", string(data))
}
