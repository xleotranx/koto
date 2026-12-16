// Package proactive implements Koto's main plugin: proactive text detection,
// AI action triage, Ghost Edit with word diff and safe in-place Replace/Undo,
// Living OS actions, Magic Ink interactive WebView widgets, floating Spotlight, and Canvas UI.
package proactive

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"koto/internal/agent"
	"koto/internal/contract/proactive"
	"koto/internal/detect"
	"koto/internal/llm"
	"koto/internal/magicink"
	"koto/internal/platform"
	"koto/internal/store"

	"github.com/xleotranx/wada-kit/contract/settings"
	"github.com/xleotranx/wada-kit/contract/shell"
	"github.com/xleotranx/wada-kit/kernel"
	"github.com/xleotranx/wada-kit/native"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

const (
	workbenchPageID = "proactive.workbench"
	secretsService  = "koto"
	secretsKeyName  = "api_key"
)

type workbenchTab int

const (
	tabRun workbenchTab = iota
	tabRecipes
	tabHistory
)

type spotlightStage int

const (
	spotOff spotlightStage = iota
	spotInput
	spotResult
)

type providerPreset struct {
	ID      string
	Label   string
	BaseURL string
	Model   string
}

var providerPresets = []providerPreset{
	{ID: "opencode-go", Label: "OpenCode Go", BaseURL: llm.DefaultBaseURL, Model: llm.DefaultModel},
	{ID: "openai", Label: "OpenAI", BaseURL: "https://api.openai.com/v1", Model: "gpt-4o-mini"},
	{ID: "openrouter", Label: "OpenRouter", BaseURL: "https://openrouter.ai/api/v1", Model: "deepseek/deepseek-chat"},
	{ID: "ollama", Label: "Ollama (Local)", BaseURL: "http://localhost:11434/v1", Model: "qwen2.5:7b"},
	{ID: "custom", Label: "Custom OpenAI-Compatible", BaseURL: "", Model: ""},
}

var hotkeyOptions = []struct {
	ID    string
	Label string
	Acc   string
}{
	{ID: "alt-t", Label: "Option + T", Acc: "alt+t"},
	{ID: "alt-q", Label: "Option + Q", Acc: "alt+q"},
	{ID: "cmd-shift-t", Label: "Cmd + Shift + T", Acc: "cmd+shift+t"},
	{ID: "cmd-alt-t", Label: "Cmd + Option + T", Acc: "cmd+alt+t"},
}

// Option customizes Plugin construction (used in tests).
type Option func(*Plugin)

// WithPanel borrows the shell window for both the canvas and selection sessions.
func WithPanel(win *mygo.Window, fit func(int, int)) Option {
	return func(p *Plugin) { p.panel = win; p.fitPanel = fit }
}

// WithBridge injects a custom platform.Bridge (e.g. a test fake).
func WithBridge(b platform.Bridge) Option {
	return func(p *Plugin) { p.bridge = b }
}

// WithHeadless disables native tray/floating windows even if mygo.App.IsReady().
func WithHeadless() Option {
	return func(p *Plugin) { p.headless = true }
}

// WithLLMClient injects a custom llm.Client (e.g. pointing at httptest.Server).
func WithLLMClient(c *llm.Client) Option {
	return func(p *Plugin) { p.llmClient = c }
}

// WithAgentRunner injects a custom PiG agent.Runner.
func WithAgentRunner(r *agent.Runner) Option {
	return func(p *Plugin) { p.agentRunner = r }
}

// Plugin is Koto's locked main plugin.
type Plugin struct {
	ctx         *kernel.Context
	host        shell.Host
	bridge      platform.Bridge
	llmClient   *llm.Client
	agentRunner *agent.Runner
	headless    bool
	fitPanel    func(width, height int)

	db *store.Store

	// Persistent settings
	setPreset   *kernel.Setting[string]
	setBaseURL  *kernel.Setting[string]
	setModel    *kernel.Setting[string]
	setTrigger  *kernel.Setting[bool]
	setHotkey   *kernel.Setting[string]
	setQuickAct *kernel.Setting[string]

	hotkeyScope *kernel.Scope // holds the global Spotlight command

	// Secrets & provider UI state
	apiKey          string
	apiKeyDraft     string
	envKeyPresent   bool
	testingConn     bool
	testOK          bool
	hasTestResult   bool
	testMsg         string
	testTask        kernel.Task
	secretTask      kernel.Task
	customBaseDraft string
	customModel     string

	// Catalog & history
	actions       []proactive.Action
	history       []store.HistoryEntry
	histQuery     string
	histFilter    string // an action ID, or "" for all
	histActions   []store.HistoryAction
	histStarred   bool
	histListState ui.ListState

	// Canvas Run & AI Triage state
	activeTab      workbenchTab
	mode           canvasMode
	viewSource     bool
	expanded       bool
	instruction    string
	undoSource     string
	runScope       *kernel.Scope
	runTask        kernel.Task
	calTask        *kernel.Task // of this run; a later run gets its own
	openTask       kernel.Task
	runGen         uint64
	selectedAction string
	activeTitle    string
	activeKind     proactive.ActionKind
	inputText      string
	lastInputHash  string
	suggestions    []proactive.Suggestion
	triaging       bool
	triageErr      string
	proposed       []proactive.ProposedAction
	triageTask     kernel.Task
	running        bool
	outputText     string
	outputErr      string
	elapsedMs      int
	showDiff       bool
	diffSpans      []detect.DiffSpan
	followupDraft  string
	conversation   []llm.Message
	calendarDraft  proactive.CalendarDraft
	hasCalendar    bool
	calendarSaved  bool
	calendarErr    string
	wbWebView      shell.WebView
	wbWebViewHTML  string
	wbMarkdownOpts markdown.Options
	agentSteps     []agent.ToolStep

	// Recipes editor state
	recipeSearch  string
	recipeCat     string
	editing       bool
	editIsNew     bool
	editDraft     proactive.Action
	editAppBoost  string
	editErr       string
	liveTestInput string
	liveTestOut   string
	liveTestErr   string
	liveTestRun   bool
	liveTestTask  kernel.Task

	// Global / floating Spotlight & Trigger state
	panel           *mygo.Window
	spotOriginal    string // immutable AX source for verified Replace and Undo
	savedMode       canvasMode
	savedExpanded   bool
	spotFocus       bool
	trigWin         *mygo.Window
	tray            *mygo.Tray
	spotWebView     shell.WebView
	spotStage       spotlightStage
	spotScroll      bool
	spotTriage      kernel.Task
	spotProposals   []proactive.Action
	spotTriageErr   string
	spotSel         proactive.SelectionContext
	spotQuery       string
	spotHighlight   int
	spotActionID    string
	spotTitle       string
	spotKind        proactive.ActionKind
	spotRunning     bool
	spotOutput      string
	spotErr         string
	spotElapsedMs   int
	spotPinned      bool
	spotShowDiff    bool
	spotDiffSpans   []detect.DiffSpan
	spotApplied     string // what Replace wrote and Undo takes back
	spotMode        proactive.OutputMode
	spotCopied      bool
	spotEditFailed  bool
	spotFollowup    string
	spotHistory     []llm.Message
	spotCalDraft    proactive.CalendarDraft
	spotHasCal      bool
	spotCalSaved    bool
	spotCalErr      string
	spotSuggestions []proactive.Suggestion
	spotGen         uint64
	spotScope       *kernel.Scope
	spotTask        kernel.Task
	spotCalTask     *kernel.Task // of this result; a later one gets its own
	spotWebHTML     string
	spotMarkdown    markdown.Options
	spotSteps       []agent.ToolStep

	trigSel    proactive.SelectionContext
	trigAnchor platform.Point

	ocrTask kernel.Task
}

// New returns the kernel factory for Koto's proactive plugin.
func New(opts ...Option) kernel.Factory {
	return func() kernel.Plugin {
		p := &Plugin{}
		for _, o := range opts {
			o(p)
		}
		return p
	}
}

func (*Plugin) Manifest() kernel.Manifest {
	return kernel.Manifest{
		ID:          "proactive",
		Title:       "Koto",
		Locked:      true,
		Description: "Proactive AI actions: Ghost Edit, Living OS Actions, and Magic Ink.",
		Requires:    []kernel.Named{shell.HostKey},
	}
}

func (p *Plugin) Setup(c *kernel.Context) error {
	p.ctx = c
	p.host = kernel.Require(c, shell.HostKey)
	if p.bridge == nil {
		p.bridge = platform.Default()
	}
	if p.llmClient == nil {
		p.llmClient = llm.NewClient()
	}
	if p.agentRunner == nil {
		p.agentRunner = agent.NewRunner()
	}
	p.histListState.KeepOffset = true
	p.recipeCat = "All"

	dbPath := ":memory:"
	if dir := p.host.DataDir(); dir != "" {
		dbPath = filepath.Join(dir, "koto.db")
	}
	db, err := store.Open(dbPath)
	if err != nil {
		return fmt.Errorf("proactive store: %w", err)
	}
	p.db = db
	c.OnDispose(func() {
		p.cleanupRuntime()
		_ = db.Close()
	})
	if err := p.db.SeedPresets(DefaultActions()); err != nil {
		return fmt.Errorf("proactive seed: %w", err)
	}

	p.setPreset = kernel.NewSetting(c, "provider-preset", "opencode-go")
	p.setBaseURL = kernel.NewSetting(c, "base-url", llm.DefaultBaseURL)
	p.setModel = kernel.NewSetting(c, "model", llm.DefaultModel)
	p.setTrigger = kernel.NewSetting(c, "floating-trigger", true)
	p.setHotkey = kernel.NewSetting(c, "hotkey", "alt-t")
	p.setQuickAct = kernel.NewSetting(c, "quick-action", "magic-checklist")

	p.customBaseDraft = p.setBaseURL.Get()
	p.customModel = p.setModel.Get()
	p.envKeyPresent = strings.TrimSpace(os.Getenv("OPENCODE_API_KEY")) != ""

	p.reloadActions()
	if p.selectedAction == "" && len(p.actions) > 0 {
		p.selectedAction = p.actions[0].ID
	}
	p.reloadHistory()

	kernel.Contribute(c, shell.Pages, workbenchPageID, 0, shell.Page{
		Title:  func() string { return p.workbenchTitle() },
		Render: p.workbenchView,
	})
	kernel.Contribute(c, shell.Strip, "proactive.strip", 0, shell.View{
		Grow:   true,
		Render: p.stripView,
	})
	kernel.Contribute(c, settings.Sections, "proactive.provider", 10, settings.Section{
		Title:       "AI Provider",
		Description: "OpenCode Go (deepseek-v4.1-flash by default) or any OpenAI-compatible endpoint.",
		Render:      p.settingsProviderView,
	})
	kernel.Contribute(c, settings.Sections, "proactive.capture", 20, settings.Section{
		Title:       "Capture & Shortcuts",
		Description: "Global Spotlight hotkey, floating selection trigger, OCR, and macOS permissions.",
		Render:      p.settingsCaptureView,
	})

	p.registerCommands(c)

	if !p.headless && mygo.App.IsReady() {
		c.Post(func() {
			p.loadSecretKeyAsync()
			p.initNativeSurfaces()
		})
	}
	return nil
}

func (p *Plugin) registerCommands(c *kernel.Context) {
	p.registerHotkey()
	kernel.Contribute(c, kernel.Commands, "proactive.spotlight.inapp", 1, kernel.Command{
		Title: "Spotlight…",
		Menu:  "Actions",
		Keys:  []string{"cmd+k"},
		Run:   p.triggerInAppSpotlight,
	})
	if p.bridge.SupportsNative() {
		kernel.Contribute(c, kernel.Commands, "proactive.ocr", 2, kernel.Command{
			Title:  "Scan Screen (OCR)…",
			Menu:   "Actions",
			Keys:   []string{"cmd+shift+o"},
			Global: "cmd+shift+o",
			Run:    func() { p.startScreenOCR(false) },
		})
	}
	kernel.Contribute(c, kernel.Commands, "proactive.run", 3, kernel.Command{
		Title: "Run Action",
		Menu:  "Actions",
		Keys:  []string{"cmd+enter"},
		Run:   p.runWorkbenchCurrent,
	})
	kernel.Contribute(c, kernel.Commands, "proactive.propose", 4, kernel.Command{
		Title: "Propose Smart Actions (AI)",
		Menu:  "Actions",
		Keys:  []string{"cmd+shift+p"},
		Run: func() {
			p.expanded = true
			if p.spotStage != spotOff {
				if !p.spotRunning {
					p.spotStage = spotInput
					p.spotQuery = ""
					p.proposeSelectionActions()
				}
				return
			}
			p.viewSource = p.hasOutcome() && !p.running
			p.proposeSmartActions()
		},
	})
	kernel.Contribute(c, kernel.Commands, "proactive.diff", 5, kernel.Command{
		Title: "Toggle Word Diff",
		Menu:  "Actions",
		Keys:  []string{"cmd+d"},
		Run: func() {
			switch p.spotStage {
			case spotInput:
				return
			case spotResult:
				p.spotShowDiff = !p.spotShowDiff
			case spotOff:
				p.showDiff = !p.showDiff
			}
		},
	})
	kernel.Contribute(c, kernel.Commands, "proactive.speak", 6, kernel.Command{
		Title: "Speak Output",
		Menu:  "Actions",
		Keys:  []string{"cmd+s"},
		Run:   p.speakActive,
	})
	kernel.Contribute(c, kernel.Commands, "proactive.tab.run", 10, kernel.Command{
		Title: "Proactive Canvas",
		Menu:  "View",
		Keys:  []string{"cmd+1"},
		Run:   func() { p.showTab(tabRun) },
	})
	kernel.Contribute(c, kernel.Commands, "proactive.tab.recipes", 11, kernel.Command{
		Title: "Action Recipes",
		Menu:  "View",
		Keys:  []string{"cmd+2"},
		Run:   func() { p.showTab(tabRecipes) },
	})
	kernel.Contribute(c, kernel.Commands, "proactive.tab.history", 12, kernel.Command{
		Title: "History",
		Menu:  "View",
		Keys:  []string{"cmd+3"},
		Run:   func() { p.showTab(tabHistory) },
	})
}

// registerHotkey binds the global Spotlight shortcut the settings name, in
// place of the one before.
func (p *Plugin) registerHotkey() {
	if p.hotkeyScope != nil {
		p.hotkeyScope.Dispose()
	}
	p.hotkeyScope = p.ctx.NewScope()
	kernel.Contribute(p.hotkeyScope, kernel.Commands, "proactive.spotlight.global", 0, kernel.Command{
		Title:  "Open Spotlight",
		Menu:   "Actions",
		Global: p.currentHotkeyAcc(),
		Run:    p.triggerGlobalSpotlight,
	})
}

func (p *Plugin) currentHotkeyAcc() string {
	id := p.setHotkey.Get()
	for _, opt := range hotkeyOptions {
		if opt.ID == id {
			return opt.Acc
		}
	}
	return hotkeyOptions[0].Acc
}

// hotkeyHint is the global Spotlight shortcut as macOS writes it, such as ⌥T.
func (p *Plugin) hotkeyHint() string {
	return strings.NewReplacer("cmd", "⌘", "shift", "⇧", "alt", "⌥", "t", "T", "q", "Q", "+", "").Replace(p.currentHotkeyAcc())
}

func (p *Plugin) cleanupRuntime() {
	p.bridge.StopMouseMonitor()
	p.bridge.ReleaseTarget(p.spotSel.TargetID)
	p.bridge.ReleaseTarget(p.trigSel.TargetID)
	p.bridge.StopSpeaking()
	if p.wbWebView != nil {
		p.wbWebView.Close()
		p.wbWebView = nil
	}
	if p.spotWebView != nil {
		p.spotWebView.Close()
		p.spotWebView = nil
	}
	if p.trigWin != nil {
		p.trigWin.Destroy()
		p.trigWin = nil
	}
	if p.tray != nil {
		p.tray.Destroy()
		p.tray = nil
	}
}

func (p *Plugin) loadSecretKeyAsync() {
	if p.headless || !mygo.App.IsReady() {
		return
	}
	kernel.Go(p.ctx, &p.secretTask, func(context.Context) (string, error) {
		raw, err := mygo.Secrets.Service(secretsService).Get(secretsKeyName)
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(raw)), nil
	}, func(key string, err error) {
		if err == nil && key != "" && p.apiKey == "" {
			p.apiKey = key
			p.apiKeyDraft = key
		}
	})
}

func (p *Plugin) saveSecretKey(key string) error {
	p.apiKey = strings.TrimSpace(key)
	if p.headless || !mygo.App.IsReady() {
		return nil
	}
	svc := mygo.Secrets.Service(secretsService)
	if p.apiKey == "" {
		err := svc.Delete(secretsKeyName)
		if errors.Is(err, mygo.ErrSecretNotFound) {
			return nil
		}
		return err
	}
	return svc.Set(secretsKeyName, []byte(p.apiKey))
}

func (p *Plugin) saveDraftAPIKey() {
	if err := p.saveSecretKey(p.apiKeyDraft); err != nil {
		p.host.Toast(ui.Toast{Title: "Couldn't save API key", Description: err.Error(), Type: native.ToastError})
		return
	}
	p.apiKeyDraft = p.apiKey
	p.hasTestResult = false
}

func (p *Plugin) effectiveAPIKey() string {
	if strings.TrimSpace(p.apiKey) != "" {
		return strings.TrimSpace(p.apiKey)
	}
	return strings.TrimSpace(os.Getenv("OPENCODE_API_KEY"))
}

func (p *Plugin) reloadActions() {
	list, err := p.db.ListActions()
	if err == nil {
		p.actions = list
	}
}

func (p *Plugin) reloadHistory() {
	if actions, err := p.db.HistoryActions(); err == nil {
		p.histActions = actions
		if !slices.ContainsFunc(actions, func(a store.HistoryAction) bool { return a.ID == p.histFilter }) {
			p.histFilter = ""
		}
	}
	list, err := p.db.SearchHistory(p.histQuery, p.histFilter, p.histStarred, 200)
	if err == nil {
		p.history = list
	}
}

// allowedFilePaths returns the local file paths the user's text explicitly references.
func allowedFilePaths(text string) []string {
	if path, _, ok := detect.FilePath(text); ok {
		return []string{path}
	}
	return nil
}

// allowedURLs returns the web addresses the agent may fetch: those in text
// and in act's prompt, unless a model wrote that prompt.
func (p *Plugin) allowedURLs(act proactive.Action, text string) []string {
	urls := agent.ExtractURLs(text)
	if _, ok := p.findAction(act.ID); ok {
		urls = append(urls, agent.ExtractURLs(act.Prompt)...)
	}
	return urls
}

func (p *Plugin) findAction(id string) (proactive.Action, bool) {
	for _, a := range p.actions {
		if a.ID == id {
			return a, true
		}
	}
	return proactive.Action{}, false
}

func (p *Plugin) computeSuggestions(sel proactive.SelectionContext) []proactive.Suggestion {
	sugs := detect.Suggest(sel)
	for _, entry := range kernel.Items(p.ctx, proactive.Detectors) {
		var extra []proactive.Suggestion
		kernel.Invoke(p.ctx, entry, func(d proactive.Detector) {
			if d.Detect != nil {
				extra = d.Detect(sel)
			}
		})
		sugs = append(sugs, extra...)
	}
	sort.SliceStable(sugs, func(i, j int) bool {
		return sugs[i].Score > sugs[j].Score
	})
	if len(sugs) > 6 {
		sugs = sugs[:6]
	}
	return sugs
}

func (p *Plugin) refreshWorkbenchSuggestions() {
	if p.inputText == p.lastInputHash {
		return
	}
	p.lastInputHash = p.inputText
	p.triageTask.Cancel()
	p.triaging = false
	p.proposed = nil
	p.triageErr = ""
	sel := proactive.SelectionContext{
		Text:   p.inputText,
		Source: "canvas",
	}
	p.suggestions = p.computeSuggestions(sel)
}

func (p *Plugin) workbenchTitle() string {
	switch p.activeTab {
	case tabRecipes:
		return "Recipes"
	case tabHistory:
		return "History"
	case tabRun:
		return "Actions"
	default:
		return "Actions"
	}
}

func (p *Plugin) runWorkbenchCurrent() {
	if p.spotStage != spotOff {
		if p.spotRunning {
			p.cancelSpotlightRun()
			p.spotStage = spotInput
			return
		}
		if p.spotStage == spotInput {
			p.submitSelection()
		}
		return
	}
	if p.running {
		p.cancelWorkbenchRun()
		return
	}
	if p.hasOutcome() && !p.viewSource {
		if act, ok := p.findAction(p.selectedAction); ok {
			p.runWorkbenchAction(act)
		}
		return
	}
	if !p.expanded {
		if p.mode == ghost && strings.TrimSpace(p.instruction) != "" {
			p.ask()
			return
		}
		p.refreshWorkbenchSuggestions()
		if actions := p.quickActions(); len(actions) > 0 {
			actions[0].run()
			return
		}
	}
	if act, ok := p.findAction(p.selectedAction); ok {
		p.runWorkbenchAction(act)
	}
}

func (p *Plugin) proposeSmartActions() {
	text := strings.TrimSpace(p.inputText)
	if text == "" {
		return
	}
	p.triaging = true
	p.triageErr = ""
	p.proposed = nil

	p.requestProposals(&p.triageTask, proactive.SelectionContext{Text: text, AppName: "macOS"}, func(list []proactive.ProposedAction, msg string) {
		p.triaging = false
		p.triageErr = msg
		p.proposed = list
	})
}

func (p *Plugin) proposeSelectionActions() {
	if strings.TrimSpace(p.spotSel.Text) == "" {
		return
	}
	p.spotTriageErr = ""
	p.spotProposals = nil
	p.requestProposals(&p.spotTriage, p.spotSel, func(list []proactive.ProposedAction, msg string) {
		p.spotTriageErr = msg
		for _, pa := range list {
			p.spotProposals = append(p.spotProposals, proposedAction(pa))
		}
		p.spotHighlight = 0
	})
}

func (p *Plugin) requestProposals(task *kernel.Task, sel proactive.SelectionContext, done func([]proactive.ProposedAction, string)) {
	msgs := BuildTriagePrompt(sel)
	baseURL := p.setBaseURL.Get()
	model := p.setModel.Get()
	apiKey := p.effectiveAPIKey()
	client := p.llmClient

	kernel.Go(p.ctx, task, func(ctx context.Context) (string, error) {
		out, _, err := client.Stream(ctx, llm.Request{
			BaseURL:  baseURL,
			APIKey:   apiKey,
			Model:    model,
			Messages: msgs,
		}, nil)
		return out, err
	}, func(raw string, err error) {
		if err != nil {
			done(nil, friendlyLLMError(err))
			return
		}
		list, ok := ParseProposedActions(raw)
		if !ok {
			done(nil, "Could not parse smart action proposals. Try again.")
			return
		}
		done(list, "")
	})
}

func (p *Plugin) runProposedAction(pa proactive.ProposedAction) {
	p.runWorkbenchAction(proposedAction(pa))
}

func proposedAction(pa proactive.ProposedAction) proactive.Action {
	act := proactive.Action{
		ID:         "proposed-" + strings.ToLower(strings.ReplaceAll(pa.Title, " ", "-")),
		PresetID:   "magic-widget",
		Name:       pa.Title,
		Kind:       pa.Kind,
		OutputMode: pa.OutputMode,
		Prompt:     pa.Prompt,
	}
	if pa.Kind == proactive.ActionOS {
		act.PresetID = "calendar-event"
	}
	return act
}

func (p *Plugin) runWorkbenchSuggestion(s proactive.Suggestion) {
	if s.Kind == proactive.ActionOS && s.FilePath != "" {
		p.openPath(&p.openTask, s, func(err error) {
			if err != nil {
				p.host.Toast(ui.Toast{Title: "Couldn't open path", Description: err.Error(), Type: native.ToastError})
			}
		})
		return
	}
	if s.Kind == proactive.ActionLocal && s.RunLocal != nil {
		p.cancelWorkbenchRun()
		p.resetWorkbenchOutcome()
		p.selectedAction = s.ActionID
		p.activeTitle = s.Title
		p.activeKind = proactive.ActionLocal
		res, err := s.RunLocal(context.Background(), proactive.SelectionContext{Text: p.inputText, Source: "canvas"})
		if err != nil {
			p.outputErr = err.Error()
			return
		}
		p.outputText = res
		p.diffSpans = detect.WordDiff(p.inputText, res)
		p.recordHistory(proactive.Action{ID: s.ActionID, Name: s.Title, Kind: proactive.ActionLocal}, "Canvas", p.inputText, res, "local", 0)
		return
	}
	if act, ok := p.findAction(s.ActionID); ok {
		p.runWorkbenchAction(act)
	}
}

func (p *Plugin) openPath(task *kernel.Task, s proactive.Suggestion, done func(error)) {
	bridge := p.bridge
	kernel.Go(p.ctx, task, func(context.Context) (struct{}, error) {
		return struct{}{}, bridge.OpenPath(s.FilePath, s.FileLine)
	}, func(_ struct{}, err error) { done(err) })
}

func (p *Plugin) cancelWorkbenchRun() {
	if p.runScope != nil {
		p.runScope.Dispose()
		p.runScope = nil
	}
	p.runTask.Cancel()
	p.runGen++
	p.running = false
}

// resetWorkbenchOutcome clears the previous result so a new one starts clean.
func (p *Plugin) resetWorkbenchOutcome() {
	p.viewSource = false
	p.running = false
	p.outputText = ""
	p.outputErr = ""
	p.elapsedMs = 0
	p.showDiff = false
	p.diffSpans = nil
	p.hasCalendar = false
	p.calendarSaved = false
	p.calendarErr = ""
	p.calTask = nil
	p.wbWebViewHTML = ""
	p.agentSteps = nil
	p.conversation = nil
	p.followupDraft = ""
}

func (p *Plugin) runWorkbenchAction(act proactive.Action) {
	text := strings.TrimSpace(p.inputText)
	if text == "" {
		p.outputErr = "Paste text or try an example first."
		return
	}
	p.cancelWorkbenchRun()
	p.runScope = p.ctx.NewScope()
	scope := p.runScope
	p.runGen++
	gen := p.runGen

	p.resetWorkbenchOutcome()
	p.selectedAction = act.ID
	p.activeTitle = act.Name
	p.activeKind = act.Kind
	p.running = true

	if act.Kind == proactive.ActionAgent {
		p.runWorkbenchAgent(scope, gen, act, text)
		return
	}

	sysPrompt := BuildSystemPrompt(act, "Koto", time.Now().Format("2006-01-02"))
	msgs := BuildMessages(sysPrompt, text, nil)
	p.conversation = msgs

	model := act.ModelOverride
	if strings.TrimSpace(model) == "" {
		model = p.setModel.Get()
	}
	baseURL := p.setBaseURL.Get()
	apiKey := p.effectiveAPIKey()
	client := p.llmClient

	show := streamTo(scope, func(text string) {
		if p.runGen == gen && p.running {
			p.outputText = text
		}
	})
	kernel.Go(scope, &p.runTask, func(ctx context.Context) (llmResult, error) {
		var acc strings.Builder
		full, ms, err := client.Stream(ctx, BuildLLMReq(baseURL, apiKey, model, msgs), func(delta string) {
			acc.WriteString(delta)
			show(acc.String())
		})
		return llmResult{Text: full, ElapsedMs: ms}, err
	}, func(res llmResult, err error) {
		p.running = false
		if err != nil {
			p.outputErr = friendlyLLMError(err)
			return
		}
		p.outputText = res.Text
		p.elapsedMs = res.ElapsedMs
		p.conversation = append(p.conversation, llm.Message{Role: "assistant", Content: res.Text})
		p.diffSpans = detect.WordDiff(text, res.Text)
		if act.Kind == proactive.ActionOS && act.PresetID == "calendar-event" {
			if draft, ok := ParseCalendarDraft(res.Text); ok {
				p.calendarDraft = draft
				p.hasCalendar = true
			}
		}
		if act.Kind == proactive.ActionMagicInk {
			p.renderWorkbenchMagicInk(act.PresetID, res.Text)
		}
		p.autoCopyWorkbench(act)
		_ = p.db.RecordUsage(act.ID)
		p.reloadActions()
		p.recordHistory(act, "Koto", text, res.Text, model, res.ElapsedMs)
	})
}

func (p *Plugin) runWorkbenchAgent(scope *kernel.Scope, gen uint64, act proactive.Action, text string) {
	model := act.ModelOverride
	if strings.TrimSpace(model) == "" {
		model = p.setModel.Get()
	}
	baseURL := p.setBaseURL.Get()
	apiKey := p.effectiveAPIKey()
	providerID := p.setPreset.Get()
	runner := p.agentRunner
	urls := p.allowedURLs(act, text)
	sysPrompt := AgentSystemPrompt("Koto", time.Now().Format("2006-01-02"), false, act.Prompt)

	show := streamTo(scope, func(text string) {
		if p.runGen == gen && p.running {
			p.outputText = text
		}
	})
	kernel.Go(scope, &p.runTask, func(ctx context.Context) (agent.Outcome, error) {
		return runner.Run(ctx, agent.Request{
			BaseURL:      baseURL,
			APIKey:       apiKey,
			ProviderID:   providerID,
			Model:        model,
			SystemPrompt: sysPrompt,
			UserText:     text,
			AppName:      "Koto",
			Writable:     false,
			Today:        time.Now().Format("2006-01-02"),
			EnableTools:  true,
			Files:        allowedFilePaths(text),
			URLs:         urls,
		}, agent.Callbacks{
			OnDelta: show,
			OnSteps: func(steps []agent.ToolStep) {
				scope.Post(func() {
					if p.runGen == gen {
						p.agentSteps = steps
					}
				})
			},
		})
	}, func(out agent.Outcome, err error) {
		p.running = false
		if err != nil {
			p.outputErr = friendlyLLMError(err)
			return
		}
		p.agentSteps = out.Steps
		p.outputText = out.Text
		p.elapsedMs = out.ElapsedMs
		if out.Replacement != "" {
			p.outputText = out.Replacement
			p.diffSpans = detect.WordDiff(text, out.Replacement)
		} else {
			p.diffSpans = detect.WordDiff(text, out.Text)
		}
		if out.Calendar != nil {
			p.calendarDraft = *out.Calendar
			p.hasCalendar = true
		}
		if out.MagicInkRaw != "" {
			p.activeKind = proactive.ActionMagicInk
			p.renderWorkbenchMagicInk(out.MagicInkKind, out.MagicInkRaw)
		}
		p.autoCopyWorkbench(act)
		_ = p.db.RecordUsage(act.ID)
		p.reloadActions()
		p.recordHistory(act, "Koto", text, p.outputText, model, out.ElapsedMs)
	})
}

func (p *Plugin) runWorkbenchFollowup(instruction string) {
	q := strings.TrimSpace(instruction)
	if q == "" || len(p.conversation) == 0 {
		return
	}
	p.cancelWorkbenchRun()
	p.runScope = p.ctx.NewScope()
	scope := p.runScope
	p.runGen++
	gen := p.runGen

	p.followupDraft = ""
	p.running = true
	p.outputErr = ""
	p.conversation = append(p.conversation, llm.Message{Role: "user", Content: q})
	msgs := append([]llm.Message(nil), p.conversation...)

	act, _ := p.findAction(p.selectedAction)
	kind := p.activeKind
	if kind == "" {
		kind = act.Kind
	}
	model := act.ModelOverride
	if strings.TrimSpace(model) == "" {
		model = p.setModel.Get()
	}
	baseURL := p.setBaseURL.Get()
	apiKey := p.effectiveAPIKey()
	client := p.llmClient
	origInput := p.inputText

	show := streamTo(scope, func(text string) {
		if p.runGen == gen && p.running {
			p.outputText = text
		}
	})
	kernel.Go(scope, &p.runTask, func(ctx context.Context) (llmResult, error) {
		var acc strings.Builder
		full, ms, err := client.Stream(ctx, BuildLLMReq(baseURL, apiKey, model, msgs), func(delta string) {
			acc.WriteString(delta)
			show(acc.String())
		})
		return llmResult{Text: full, ElapsedMs: ms}, err
	}, func(res llmResult, err error) {
		p.running = false
		if err != nil {
			p.outputErr = friendlyLLMError(err)
			return
		}
		p.outputText = res.Text
		p.elapsedMs = res.ElapsedMs
		p.conversation = append(p.conversation, llm.Message{Role: "assistant", Content: res.Text})
		p.diffSpans = detect.WordDiff(origInput, res.Text)
		if kind == proactive.ActionMagicInk {
			presetID := act.PresetID
			if presetID == "" {
				presetID = "magic-widget"
			}
			p.renderWorkbenchMagicInk(presetID, res.Text)
		}
		p.autoCopyWorkbench(act)
	})
}

// autoCopyWorkbench copies the result of an action set to do so.
func (p *Plugin) autoCopyWorkbench(act proactive.Action) {
	if act.OutputMode != proactive.OutputCopy || p.outputText == "" {
		return
	}
	if err := p.host.Copy(p.outputText); err != nil {
		p.host.Toast(ui.Toast{Title: "Couldn't copy the result", Description: err.Error(), Type: native.ToastError})
		return
	}
	p.host.Toast(ui.Toast{Title: "Copied to clipboard", Description: act.Name, Type: native.ToastSuccess})
}

func (p *Plugin) renderWorkbenchMagicInk(presetID, raw string) {
	dark := p.isDark()
	htmlDoc := magicink.RenderWidget(presetID, raw, dark)
	p.wbWebViewHTML = htmlDoc
	if p.wbWebView == nil {
		wv, err := p.host.NewWebView()
		if err != nil {
			return
		}
		p.wbWebView = wv
	}
	path, err := p.writeMagicInkFile("workbench.html", htmlDoc)
	if err == nil {
		_ = p.wbWebView.LoadFile(path)
	}
}

func (p *Plugin) writeMagicInkFile(name, htmlDoc string) (string, error) {
	dir := p.host.DataDir()
	if dir == "" {
		dir = os.TempDir()
	}
	sub := filepath.Join(dir, "magicink")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(sub, name)
	return path, os.WriteFile(path, []byte(htmlDoc), 0o600)
}

// saveCalendarEvent creates d's event. A later run does not cancel it: that
// could stop it halfway, with no telling whether the event exists.
func (p *Plugin) saveCalendarEvent(task *kernel.Task, d proactive.CalendarDraft, done func(error)) {
	bridge := p.bridge
	kernel.Go(p.ctx, task, func(ctx context.Context) (struct{}, error) {
		return struct{}{}, bridge.CreateCalendarEvent(ctx, d.Title, d.StartISO, d.EndISO, d.Notes)
	}, func(_ struct{}, err error) { done(err) })
}

func (p *Plugin) calendarFailedToast(d proactive.CalendarDraft, err error) {
	p.host.Toast(ui.Toast{Title: "Couldn't add " + d.Title, Description: err.Error(), Type: native.ToastError})
}

func (p *Plugin) confirmWorkbenchCalendar() {
	if !p.hasCalendar || p.calendarSaved || p.calTask != nil && p.calTask.Running() {
		return
	}
	d := p.calendarDraft
	p.calendarErr = ""
	task := &kernel.Task{}
	p.calTask = task
	p.saveCalendarEvent(task, d, func(err error) {
		p.finishCalendarSave(task, d, err)
		if err == nil {
			p.host.Toast(ui.Toast{Title: "Calendar event added", Description: d.Title, Type: native.ToastSuccess})
		}
	})
}

// finishCalendarSave reports a save on the card that holds its task now: a
// selection result can move to the canvas while its event is being saved.
func (p *Plugin) finishCalendarSave(task *kernel.Task, d proactive.CalendarDraft, err error) {
	var saved *bool
	var failure *string
	switch task {
	case p.calTask:
		saved, failure = &p.calendarSaved, &p.calendarErr
	case p.spotCalTask:
		saved, failure = &p.spotCalSaved, &p.spotCalErr
	default:
		if err != nil {
			p.calendarFailedToast(d, err)
		}
		return
	}
	if err != nil {
		*failure = err.Error()
		return
	}
	*saved = true
}

func (p *Plugin) recordHistory(act proactive.Action, appName, input, output, model string, ms int) {
	_ = p.db.AddHistory(store.HistoryEntry{
		ActionID:   act.ID,
		ActionName: act.Name,
		Kind:       act.Kind,
		SourceApp:  appName,
		InputText:  input,
		OutputText: output,
		Model:      model,
		ElapsedMs:  ms,
	})
	p.reloadHistory()
}

func (p *Plugin) testProviderConnection() {
	p.testingConn = true
	p.hasTestResult = false
	p.testMsg = ""
	baseURL := p.setBaseURL.Get()
	model := p.setModel.Get()
	apiKey := p.effectiveAPIKey()
	client := p.llmClient
	kernel.Go(p.ctx, &p.testTask, func(ctx context.Context) (int, error) {
		return client.TestConnection(ctx, baseURL, apiKey, model)
	}, func(ms int, err error) {
		p.testingConn = false
		p.hasTestResult = true
		if err != nil {
			p.testOK = false
			p.testMsg = friendlyLLMError(err)
			return
		}
		p.testOK = true
		p.testMsg = fmt.Sprintf("Connected to %s (%d ms)", model, ms)
	})
}

func (p *Plugin) startScreenOCR(openSpotlight bool) {
	if !p.bridge.SupportsNative() {
		p.host.Toast(ui.Toast{Title: "Screen OCR is only available on macOS", Type: native.ToastInfo})
		return
	}
	bridge := p.bridge
	kernel.Go(p.ctx, &p.ocrTask, func(context.Context) (string, error) {
		return bridge.ScanScreenOCR("en-US", "")
	}, func(text string, err error) {
		if err != nil {
			p.host.Toast(ui.Toast{Title: "Screen OCR", Description: err.Error(), Type: native.ToastError})
			return
		}
		if strings.TrimSpace(text) == "" {
			return
		}
		if openSpotlight {
			p.openSpotlightWithSelection(proactive.SelectionContext{
				Text:    text,
				AppName: "Screen OCR",
				Source:  "ocr",
			}, p.bridge.CursorPos())
			return
		}
		p.endSelection()
		p.setSource(text)
		p.showTab(tabRun)
	})
}

func (p *Plugin) speakActive() {
	text := p.outputText
	if p.spotStage == spotInput {
		text = p.spotSel.Text
	}
	if p.spotStage == spotResult {
		text = p.spotOutput
	}
	if strings.TrimSpace(text) == "" {
		return
	}
	if !p.bridge.Speak(text, "") {
		p.host.Toast(ui.Toast{Title: "Speech unavailable", Type: native.ToastInfo})
	}
}

func (p *Plugin) isDark() bool {
	switch p.host.Appearance() {
	case "light":
		return false
	case "dark":
		return true
	default:
		return true
	}
}

type llmResult struct {
	Text      string
	ElapsedMs int
}

func friendlyLLMError(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, llm.ErrMissingKey) {
		return "Missing API key. Add one in Settings -> AI Provider or set OPENCODE_API_KEY."
	}
	if errors.Is(err, llm.ErrInvalidKey) {
		return "Invalid API key. Check your key in Settings -> AI Provider."
	}
	if errors.Is(err, context.Canceled) {
		return "Cancelled."
	}
	return err.Error()
}
