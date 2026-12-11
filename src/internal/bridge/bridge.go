package bridge

import (
	"context"
	"encoding/json"
	"errors"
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
	debug.Info("bridge", "message event=%s bytes=%d", event, len(payload))
	switch event {
	case "ui.ready":
		debug.Info("bridge", "ui.ready received; sending app.ready and bootstrapping")
		if b.mgr != nil {
			b.notify("app.ready", b.mgr.Status())
			go b.bootstrap()
		}
	case "rpc":
		var req Request
		if err := json.Unmarshal(unwrap(payload), &req); err != nil {
			debug.Error("bridge", "invalid rpc payload err=%v", err)
			b.send(Response{OK: false, Error: &Error{Code: "usage", Message: "invalid rpc payload"}})
			return
		}
		debug.Info("bridge", "rpc received id=%s method=%s", req.ID, req.Method)
		go b.dispatch(req)
	case "debug":
		debug.Debug("ui", "%s", string(unwrap(payload)))
	default:
		debug.Warn("bridge", "unknown event=%s", event)
	}
}

func (b *Bridge) bootstrap() {
	if b.mgr == nil {
		return
	}
	debug.Info("bridge", "bootstrap start: discover folders")
	if err := b.mgr.Discover(b.ctx); err != nil {
		debug.Error("bridge", "bootstrap discover failed: %v", err)
		b.notify("mail.error", map[string]string{"message": err.Error()})
	}
	if folders, err := b.mgr.Folders(b.ctx); err == nil {
		debug.Info("bridge", "bootstrap folders loaded count=%d", len(folders))
		b.notify("mail.folders.changed", folders)
	} else {
		debug.Error("bridge", "bootstrap folders load failed: %v", err)
	}
	debug.Info("bridge", "bootstrap enqueue sync for all folders")
	if err := b.mgr.EnqueueAll(); err != nil {
		debug.Error("bridge", "bootstrap enqueue failed: %v", err)
		b.notify("mail.error", map[string]string{"message": err.Error()})
	}
}

func (b *Bridge) Refresh() {
	if b.mgr == nil {
		return
	}
	debug.Info("bridge", "refresh requested")
	if err := b.mgr.EnqueueAll(); err != nil {
		debug.Error("bridge", "refresh enqueue failed: %v", err)
		b.notify("mail.error", map[string]string{"message": err.Error()})
	}
}

func (b *Bridge) dispatch(req Request) {
	start := time.Now()
	if req.Method == MethodRefresh || req.Method == MethodFetchAll {
		resp := Response{ID: req.ID, OK: true, Result: map[string]bool{"started": true}}
		var err error
		switch req.Method {
		case MethodRefresh:
			var p FolderParams
			if parseErr := decode(req.Params, &p); parseErr != nil {
				err = parseErr
			} else if p.Mailbox == "" {
				debug.Info("bridge", "rpc refresh all id=%s", req.ID)
				err = b.mgr.EnqueueAll()
			} else {
				debug.Info("bridge", "rpc refresh id=%s account=%s mailbox=%s", req.ID, p.AccountID, p.Mailbox)
				err = b.mgr.PrioritizeRefresh(p.Key())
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
					debug.Info("bridge", "rpc fetch_all start id=%s account=%s mailbox=%s", req.ID, p.AccountID, p.Mailbox)
					go b.runFetchAll(p, fetchKey)
				}
			}
		}
		if err != nil {
			debug.Error("bridge", "rpc %s failed id=%s err=%v", req.Method, req.ID, err)
			resp = Response{ID: req.ID, OK: false, Error: &Error{Code: "error", Message: err.Error()}}
		} else {
			debug.Info("bridge", "rpc %s accepted id=%s elapsed=%s", req.Method, req.ID, time.Since(start).Round(time.Millisecond))
		}
		b.send(resp)
		return
	}
	if req.Method == MethodMore {
		resp := Response{ID: req.ID, OK: true}
		var p MoreParams
		err := decode(req.Params, &p)
		if err == nil {
			debug.Info("bridge", "rpc more start id=%s account=%s mailbox=%s count=%d", req.ID, p.AccountID, p.Mailbox, p.Count)
			ctx, cancel := context.WithTimeout(b.ctx, syncTimeout)
			var messages []mail.Message
			var stats mail.Stats
			// Widen the visible window first, then wait for the remote refresh at
			// interactive priority. Keeping this RPC open also keeps the UI's
			// more-loading state active until older messages are actually fetched.
			messages, _, err = b.mgr.MoreCached(ctx, p.Key(), p.Count)
			if err == nil {
				err = b.mgr.RefreshInteractive(ctx, p.Key())
			}
			if err == nil {
				messages, err = b.mgr.List(ctx, p.Key())
			}
			if err == nil {
				stats, err = b.mgr.Stats(ctx, p.Key())
			}
			cancel()
			if err == nil {
				resp.Result = map[string]any{"messages": messages, "stats": stats}
			}
		}
		if err != nil {
			debug.Error("bridge", "rpc more failed id=%s err=%v", req.ID, err)
			resp = Response{ID: req.ID, OK: false, Error: &Error{Code: "error", Message: err.Error()}}
		} else {
			debug.Info("bridge", "rpc more done id=%s elapsed=%s", req.ID, time.Since(start).Round(time.Millisecond))
		}
		b.send(resp)
		return
	}
	debug.Info("bridge", "rpc dispatch start id=%s method=%s", req.ID, req.Method)
	ctx, cancel := context.WithTimeout(b.ctx, b.timeout)
	defer cancel()
	result, err := b.call(ctx, req.Method, req.Params)
	debug.Info("bridge", "rpc dispatch done id=%s method=%s ok=%t elapsed=%s err=%v", req.ID, req.Method, err == nil, time.Since(start).Round(time.Millisecond), err)
	resp := Response{ID: req.ID, OK: err == nil, Result: result}
	if err != nil {
		resp.Error = &Error{Code: "error", Message: err.Error()}
	}
	b.send(resp)
}

func (b *Bridge) runFetchAll(p FolderParams, fetchKey string) {
	defer b.fetching.Delete(fetchKey)
	ctx, cancel := context.WithTimeout(b.ctx, fetchAllTimeout)
	defer cancel()
	if b.mgr == nil {
		return
	}
	if err := b.mgr.FetchAllInteractive(ctx, p.Key()); err != nil {
		if errors.Is(err, mail.ErrSyncPreempted) {
			return
		}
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
