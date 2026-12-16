package proactive

import (
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"koto/internal/agent"
	"koto/internal/contract/proactive"

	"github.com/egoist/mygo/ui"
	"github.com/xleotranx/wada-kit/kittest"
)

const (
	testWidget  = "<style>.a{color:red}</style>\n<button>Vote</button>\n<script>\nlet n = 1;\n</script>"
	widgetReply = "Here's a compact HTML widget.\n```html\n" + testWidget + "\n```\n### How This Works\nClick to vote."
)

// newWidgetRig is a rig whose model explains the widget it was asked for.
func newWidgetRig(t *testing.T) *rig {
	t.Helper()
	r := newRig(t)
	r.host.Data = t.TempDir()
	r.host.Web = func(int) *kittest.WebView { return &kittest.WebView{} }
	r.answer.Store(widgetReply)
	return r
}

func checkWidget(t *testing.T, name, output, want, doc string, kind proactive.ActionKind) {
	t.Helper()
	if output != want || kind != proactive.ActionMagicInk {
		t.Errorf("%s: kind=%q output=%q", name, kind, output)
	}
	if !strings.Contains(doc, html.EscapeString("<button>Vote</button>")) || strings.Contains(doc, "How This Works") || strings.Contains(doc, "```") {
		t.Errorf("%s: page = %s", name, doc)
	}
}

func TestOnlyTheWidgetShows(t *testing.T) {
	for id, want := range map[string]string{
		"magic-widget":    testWidget,
		"proactive-agent": widgetReply, // it may be an answer with an example in it
	} {
		r := newWidgetRig(t)
		r.inputText = "move the design review"
		r.runWorkbenchAction(r.action(t, id))
		r.h.Flush()
		checkWidget(t, id+" in canvas", r.outputText, want, r.wbWebViewHTML, r.activeKind)

		r.triggerGlobalSpotlight()
		r.executeSpotlightAction(r.action(t, id), "")
		r.h.Flush()
		checkWidget(t, id+" on selection", r.spotOutput, want, r.spotWebHTML, r.spotKind)
		if len(r.history) != 2 || r.history[0].Kind != proactive.ActionMagicInk || r.history[0].OutputText != want {
			t.Errorf("%s: history = %+v", id, r.history)
		}

		tt := ui.NewTester(func(c *ui.Context) { r.workbenchView(c) }, 600, 660)
		tt.Frame()
		if _, ok := tt.Find("Web page"); !ok {
			t.Errorf("%s: no web page on screen", id)
		}
		if shown := tt.HasText("Click to vote."); shown != (id == "proactive-agent") {
			t.Errorf("%s: the model's words are on screen = %v", id, shown)
		}
		if _, ok := tt.Find("Replace"); ok {
			t.Errorf("%s: offers to write the widget's code into the user's text", id)
		}
	}
}

func TestWidgetFollowupAndHistory(t *testing.T) {
	r := newWidgetRig(t)
	r.inputText = "move the design review"
	r.runWorkbenchAction(r.action(t, "magic-widget"))
	r.h.Flush()
	r.runWorkbenchFollowup("bigger")
	r.h.Flush()
	checkWidget(t, "follow-up", r.outputText, testWidget, r.wbWebViewHTML, r.activeKind)

	r.showTab(tabHistory)
	r.setSource("something else")
	tt := ui.NewTester(func(c *ui.Context) { r.workbenchView(c) }, 600, 660)
	tt.Frame()
	if err := tt.Click("Open"); err != nil {
		t.Fatal(err)
	}
	checkWidget(t, "from history", r.outputText, testWidget, r.wbWebViewHTML, r.activeKind)
}

func TestAgentEditOfMarkupStaysText(t *testing.T) {
	r := newWidgetRig(t)
	r.inputText = "<button>Vote</button>"
	r.runWorkbenchAction(r.action(t, "proactive-agent"))
	r.h.Flush()
	if r.outputText != widgetReply || r.wbWebViewHTML != "" {
		t.Fatalf("output = %q", r.outputText)
	}
}

func TestWidgetCodeDoesNotStream(t *testing.T) {
	r := newWidgetRig(t)
	r.inputText = "move the design review"
	r.runWorkbenchAction(r.action(t, "magic-widget"))
	tt := ui.NewTester(func(c *ui.Context) { r.workbenchView(c) }, 600, 660)
	tt.Frame()
	if !tt.HasText("Building widget…") || r.outputText != "" {
		t.Fatalf("while running: output = %q", r.outputText)
	}
	r.h.Flush()
}

func TestAgentAnswerKeepsItsWordsInHistory(t *testing.T) {
	r := newWidgetRig(t)
	r.inputText = "how do I centre a div?"
	r.runWorkbenchAction(r.action(t, "proactive-agent"))
	r.h.Flush()
	r.showTab(tabHistory)
	r.setSource("something else")
	r.clickPanel(t, "Open")
	checkWidget(t, "from history", r.outputText, widgetReply, r.wbWebViewHTML, r.activeKind)
}

// An agent that makes a widget and rewrites the text leaves the user both.
func TestAgentRewriteNextToAWidget(t *testing.T) {
	r := newWidgetRig(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		choice := `{"delta":{"content":"Done."},"finish_reason":"stop"}`
		if !strings.Contains(string(body), `"role":"tool"`) {
			choice = `{"delta":{"tool_calls":[
				{"index":0,"id":"a","type":"function","function":{"name":"propose_replace","arguments":"{\"replacement\":\"new text\"}"}},
				{"index":1,"id":"b","type":"function","function":{"name":"render_magic_ink","arguments":"{\"kind\":\"checklist\",\"content\":\"{\\\"items\\\":[{\\\"text\\\":\\\"a\\\"}]}\"}"}}
			]},"finish_reason":"tool_calls"}`
		}
		_, _ = fmt.Fprintf(w, "data: {\"choices\":[%s]}\n\ndata: [DONE]\n\n", strings.Join(strings.Fields(choice), " "))
	}))
	defer srv.Close()
	_ = r.setBaseURL.Set(srv.URL)
	r.triggerGlobalSpotlight()
	r.executeSpotlightAction(r.action(t, "proactive-agent"), "tidy it and list the tasks")
	r.h.Flush()
	if r.spotOutput != "new text" || r.spotWebHTML == "" {
		t.Fatalf("output = %q, err = %q", r.spotOutput, r.spotErr)
	}
	var outputs []string
	for _, e := range r.history {
		outputs = append(outputs, e.OutputText)
	}
	if len(outputs) != 2 || !slices.Contains(outputs, "new text") || !slices.Contains(outputs, `{"items":[{"text":"a"}]}`) {
		t.Errorf("history = %q", outputs)
	}
	r.clickPanel(t, "Replace")
	if r.bridge.applied != "new text" {
		t.Errorf("Replace wrote %q", r.bridge.applied)
	}
}

func TestPromoteWidgetLeavesARewriteAlone(t *testing.T) {
	out := agent.Outcome{Text: widgetReply, Replacement: "new text"}
	promoteWidget(&out, "old text")
	if out.MagicInkRaw != "" {
		t.Errorf("made %q a widget", out.MagicInkRaw)
	}
}

// A follow-up makes a new page, which starts with what the user did in the old
// one, even when they did nothing in the one between.
func TestFollowupKeepsWhatTheUserDid(t *testing.T) {
	const did, carried = `{"n":"5"}`, `{&#34;n&#34;:&#34;5&#34;}`
	for _, onSelection := range []bool{false, true} {
		r := newWidgetRig(t)
		run, followup, doc := r.runWorkbenchAction, r.runWorkbenchFollowup, &r.wbWebViewHTML
		r.inputText = "move the design review"
		if onSelection {
			r.triggerGlobalSpotlight()
			run = func(a proactive.Action) { r.executeSpotlightAction(a, "") }
			followup, doc = r.runSpotlightFollowup, &r.spotWebHTML
		}
		run(r.action(t, "magic-widget"))
		r.h.Flush()
		web := r.host.WebViews[0]
		for i, state := range []string{did, ""} {
			web.EvalFunc = reporting(state, 0)
			followup("bigger")
			r.h.Flush()
			if !strings.Contains(*doc, carried) {
				t.Errorf("on selection = %v: follow-up %d lost what the user did", onSelection, i+1)
			}
		}
		run(r.action(t, "magic-widget"))
		r.h.Flush()
		followup("smaller")
		r.h.Flush()
		if strings.Contains(*doc, carried) {
			t.Errorf("on selection = %v: a new widget starts with the old one's state", onSelection)
		}
	}
}
