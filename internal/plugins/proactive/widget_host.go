package proactive

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"koto/internal/platform"
	"koto/internal/widgetdata"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/xleotranx/hako/miniapp"
	"github.com/xleotranx/hako/openui"
	"github.com/xleotranx/wada-kit/kernel"
	"github.com/xleotranx/wada-kit/native"
)

// widgetHost implements miniapp.Host for both the workbench preview and pinned
// desktop widgets. All methods run on the UI thread and never block.
type widgetHost struct {
	p         *Plugin
	desk      *deskWidget // nil for workbench preview
	scope     *kernel.Scope
	stateTask kernel.Task
	disposed  bool
}

func (p *Plugin) newWorkbenchHost() *widgetHost {
	if p.wbHost != nil {
		p.wbHost.dispose()
	}
	h := &widgetHost{p: p, scope: p.ctx.NewScope()}
	p.wbHost = h
	return h
}

func (p *Plugin) newDeskHost(d *deskWidget) *widgetHost {
	return &widgetHost{p: p, desk: d, scope: p.ctx.NewScope()}
}

func (h *widgetHost) dispose() {
	if h == nil || h.disposed {
		return
	}
	h.disposed = true
	if h.scope != nil {
		h.scope.Dispose()
		h.scope = nil
	}
}

func (h *widgetHost) targetApp() *miniapp.App {
	if h.desk != nil {
		return h.desk.app
	}
	return h.p.wbApp
}

func (h *widgetHost) Changed() {
	if h.disposed || h.desk == nil || h.desk.app == nil || h.scope == nil {
		return
	}
	d := h.desk
	p := h.p
	next := encodeWidgetState(d.app.State())
	if next == d.State {
		return
	}
	d.State = next
	d.stateDirty = true
	kernel.Go(h.scope, &h.stateTask, func(ctx context.Context) (struct{}, error) {
		select {
		case <-ctx.Done():
			return struct{}{}, ctx.Err()
		case <-time.After(deskSaveDelay):
		}
		return struct{}{}, nil
	}, func(_ struct{}, err error) {
		if err == nil && !h.disposed && d.stateDirty {
			p.saveDeskWidget(d)
		}
	})
}

func (h *widgetHost) Event(e openui.Event) {
	if h.disposed || e.Type != openui.EventMessage {
		return
	}
	msg := strings.TrimSpace(openui.ToText(e.Params["message"]))
	if msg == "" {
		return
	}
	p := h.p
	if h.desk != nil {
		d := h.desk
		p.ctx.Post(func() {
			p.refineDeskWidget(d)
			p.runWorkbenchOpenUIFollowup(msg)
		})
		return
	}
	p.ctx.Post(func() {
		p.runWorkbenchOpenUIFollowup(msg)
	})
}

func (h *widgetHost) Fetch(f openui.Fetch) {
	if h.disposed || h.scope == nil {
		return
	}
	p := h.p
	d := h.desk
	target := h.targetApp()
	if target == nil {
		return
	}

	var binding widgetdata.Binding
	var expectedRev string
	if d != nil {
		binding = widgetdata.Binding{Folder: d.Folder, DataFile: d.DataFile}
		expectedRev = d.revision
	}

	type fetchResult struct {
		data  any
		rev   string
		toast ui.Toast
	}

	kernel.Go(h.scope, new(kernel.Task), func(ctx context.Context) (fetchResult, error) {
		switch f.Tool {
		case "calendar.add":
			if !f.Mutation {
				return fetchResult{}, errors.New("calendar.add must be called as a Mutation")
			}
			title := strings.TrimSpace(openui.ToText(f.Args["title"]))
			startISO := strings.TrimSpace(openui.ToText(f.Args["start_iso"]))
			endISO := strings.TrimSpace(openui.ToText(f.Args["end_iso"]))
			notes := strings.TrimSpace(openui.ToText(f.Args["notes"]))
			if title == "" || startISO == "" || endISO == "" {
				return fetchResult{}, errors.New("title, start_iso, and end_iso are required")
			}
			result, err := p.bridge.CreateCalendarEvent(ctx, title, startISO, endISO, notes)
			if err != nil {
				return fetchResult{}, err
			}
			if result == platform.CalendarImportOpened {
				return fetchResult{
					data:  map[string]any{"ok": false, "title": title, "importOpened": true, "message": calendarImportMessage},
					toast: ui.Toast{Title: "Calendar file opened", Description: calendarImportMessage, Type: native.ToastInfo},
				}, nil
			}
			return fetchResult{
				data:  map[string]any{"ok": true, "title": title, "importOpened": false},
				toast: ui.Toast{Title: "Added to Calendar", Type: native.ToastSuccess},
			}, nil

		case "file.open":
			if !f.Mutation {
				return fetchResult{}, errors.New("file.open must be called as a Mutation")
			}
			path := strings.TrimSpace(openui.ToText(f.Args["path"]))
			line := int(openui.ToNumber(f.Args["line"]))
			if path == "" {
				return fetchResult{}, errors.New("path is required")
			}
			if err := p.bridge.OpenPath(path, line); err != nil {
				return fetchResult{}, err
			}
			return fetchResult{data: map[string]any{"ok": true}}, nil

		case "speak":
			if !f.Mutation {
				return fetchResult{}, errors.New("speak must be called as a Mutation")
			}
			text := strings.TrimSpace(openui.ToText(f.Args["text"]))
			locale := strings.TrimSpace(openui.ToText(f.Args["locale"]))
			if text == "" {
				return fetchResult{}, errors.New("text is required")
			}
			ok := p.bridge.Speak(text, locale)
			return fetchResult{data: map[string]any{"ok": ok}}, nil

		case "clipboard.read":
			return fetchResult{data: map[string]any{"text": p.readClipboardText()}}, nil

		case "folder.list":
			if strings.TrimSpace(binding.Folder) == "" {
				return fetchResult{}, errors.New("no folder is bound to this widget")
			}
			rows, err := widgetdata.FolderList(ctx, binding.Folder)
			if err != nil {
				return fetchResult{}, err
			}
			items := make([]any, len(rows))
			for i, r := range rows {
				items[i] = r
			}
			return fetchResult{data: map[string]any{"rows": items}}, nil

		case "file.read_table":
			if strings.TrimSpace(binding.DataFile) == "" {
				return fetchResult{}, errors.New("no data file is bound to this widget")
			}
			rows, headers, rev, err := widgetdata.ReadTable(binding.DataFile)
			if err != nil {
				return fetchResult{}, err
			}
			items := make([]any, len(rows))
			for i, r := range rows {
				items[i] = r
			}
			hdrs := make([]any, len(headers))
			for i, col := range headers {
				hdrs[i] = col
			}
			return fetchResult{data: map[string]any{"rows": items, "headers": hdrs}, rev: rev}, nil

		case "file.write_table":
			if !f.Mutation {
				return fetchResult{}, errors.New("file.write_table must be called as a Mutation")
			}
			if strings.TrimSpace(binding.DataFile) == "" {
				return fetchResult{}, errors.New("no data file is bound to this widget")
			}
			rawRows, ok := f.Args["rows"].([]any)
			if !ok {
				return fetchResult{}, errors.New("file.write_table needs a rows array")
			}
			rows := make([]map[string]any, 0, len(rawRows))
			for i, it := range rawRows {
				m, ok := it.(map[string]any)
				if !ok {
					return fetchResult{}, fmt.Errorf("file.write_table row %d is not an object", i+1)
				}
				rows = append(rows, m)
			}
			var headers []string
			if rawHdrs, ok := f.Args["headers"].([]any); ok {
				for _, col := range rawHdrs {
					headers = append(headers, openui.ToText(col))
				}
			}
			newRev, err := widgetdata.WriteTable(binding.DataFile, rows, headers, expectedRev)
			if err != nil {
				return fetchResult{}, err
			}
			return fetchResult{data: map[string]any{"ok": true, "rows": rawRows}, rev: newRev}, nil

		case "file.read_text":
			if strings.TrimSpace(binding.DataFile) == "" {
				return fetchResult{}, errors.New("no data file is bound to this widget")
			}
			text, rev, err := widgetdata.ReadText(binding.DataFile)
			if err != nil {
				return fetchResult{}, err
			}
			return fetchResult{data: map[string]any{"text": text}, rev: rev}, nil

		default:
			return fetchResult{}, fmt.Errorf("unknown tool %q", f.Tool)
		}
	}, func(res fetchResult, err error) {
		if h.disposed {
			return
		}
		if err == nil && d != nil && res.rev != "" {
			d.revision = res.rev
		}
		if err == nil && res.toast.Title != "" {
			p.host.Toast(res.toast)
		}
		if target := h.targetApp(); target != nil {
			target.Deliver(f.ID, res.data, err)
		}
		if d != nil && d.win != nil {
			d.win.Invalidate()
		}
	})
}

func (p *Plugin) readClipboardText() string {
	if p.clipRead != nil {
		return p.clipRead()
	}
	if !p.headless && mygo.App.IsReady() {
		return mygo.Clipboard.ReadText()
	}
	return ""
}

func kotoTools(b widgetdata.Binding) []miniapp.Tool {
	tools := []miniapp.Tool{
		{
			Signature: `calendar.add({title: string, start_iso: string, end_iso: string, notes?: string}) → {ok: boolean, importOpened: boolean, message?: string}`,
			About:     "Add a calendar event or open it for import. A true ok confirms creation. Show message when importOpened is true. Timestamps use YYYY-MM-DD HH:MM:SS.",
			Changes:   true,
		},
		{
			Signature: `file.open({path: string, line?: number}) → {ok: boolean}`,
			About:     "Open a local file (optionally at a 1-based line) in its default app.",
			Changes:   true,
		},
		{
			Signature: `speak({text: string, locale?: string}) → {ok: boolean}`,
			About:     "Read text aloud using the OS speech synthesizer.",
			Changes:   true,
		},
		{
			Signature: `clipboard.read({}) → {text: string}`,
			About:     "Read the current plain text from the clipboard.",
			Changes:   false,
		},
	}
	if strings.TrimSpace(b.Folder) != "" {
		tools = append(tools, miniapp.Tool{
			Signature: `folder.list({}) → {rows: {name, size, extension, modified}[]}`,
			About:     "List visible regular files in the widget's bound local folder.",
			Changes:   false,
		})
	}
	if strings.TrimSpace(b.DataFile) != "" {
		tools = append(tools,
			miniapp.Tool{
				Signature: `file.read_table({}) → {rows: object[], headers: string[]}`,
				About:     "Read the bound CSV, TSV, JSON, or Markdown checklist file as rows.",
				Changes:   false,
			},
			miniapp.Tool{
				Signature: `file.write_table({rows: object[], headers?: string[]}) → {ok: boolean}`,
				About:     "Save updated rows back to the bound CSV, TSV, JSON, or Markdown file. Read the current table before editing it.",
				Changes:   true,
			},
			miniapp.Tool{
				Signature: `file.read_text({}) → {text: string}`,
				About:     "Read the raw text of the bound file.",
				Changes:   false,
			},
		)
	}
	return tools
}

func encodeWidgetState(m map[string]any) string {
	if len(m) == 0 {
		return ""
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return ""
	}
	return string(raw)
}

func decodeWidgetState(raw string) map[string]any {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var m map[string]any
	if json.Unmarshal([]byte(raw), &m) != nil {
		return nil
	}
	return m
}
