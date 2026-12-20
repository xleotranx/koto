// Package proactive implements Koto's main plugin: proactive text detection,
// split-button trigger, Ghost Edit with word diff, Living OS actions, and
// Magic Ink interactive WebView widgets.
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
	"sync/atomic"
	"time"

	"koto/internal/agent"
	"koto/internal/contract/proactive"
	"koto/internal/detect"
	"koto/internal/llm"
	"koto/internal/platform"
	"koto/internal/store"

	"github.com/xleotranx/wada-kit/contract/settings"
	"github.com/xleotranx/wada-kit/contract/shell"
	"github.com/xleotranx/wada-kit/kernel"
	"github.com/xleotranx/wada-kit/native"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/xleotranx/hako/miniapp"
)

const (
	workbenchPageID = "proactive.workbench"
	secretsService  = "koto"
	secretsKeyName  = "api_key"
)

type workbenchTab int

const (
	tabRun workbenchTab = iota
	tabHistory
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

// Option customizes Plugin construction (used in tests).
type Option func(*Plugin)

// WithPanel gives the plugin the shell window and sizing callback.
func WithPanel(win *mygo.Window, fit func(int, int)) Option {
	return func(p *Plugin) {
		p.panel = win
		p.fitPanel = fit
	}
}

// WithDesktop lets the user pin widgets to the desktop, in windows open makes.
func WithDesktop(open proactive.OpenDesktopWindow) Option {
	return func(p *Plugin) { p.openDesk = open }
}

// WithBridge injects a custom platform.Bridge (e.g. a test fake).
func WithBridge(b platform.Bridge) Option {
	return func(p *Plugin) { p.bridge = b }
}

// WithHeadless disables native tray and trigger surfaces even if mygo.App.IsReady().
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
	panel       *mygo.Window
	fitPanel    func(width, height int)
	openDesk    proactive.OpenDesktopWindow // nil without a desktop

	db *store.Store

	// Persistent settings
	setPreset         *kernel.Setting[string]
	setBaseURL        *kernel.Setting[string]
	setModel          *kernel.Setting[string]
	setDesk           *kernel.Setting[bool]
	setTrigger        *kernel.Setting[bool]
	setAISuggest      *kernel.Setting[bool]
	setDefaultReadOnly *kernel.Setting[string]
	setDefaultEditable *kernel.Setting[string]
	setLangA          *kernel.Setting[string]
	setLangB          *kernel.Setting[string]
	setIgnoredApps    *kernel.Setting[string]

	// Secrets & provider UI state
	apiKey          string
	apiKeyDraft     string
	testingConn     bool
	testOK          bool
	hasTestResult   bool
	testMsg         string
	testTask        kernel.Task
	secretTask      kernel.Task
	ollamaTask      kernel.Task
	ollamaProbeURL  string
	customBaseDraft string
	customModel     string
	langADraft      string
	langBDraft      string

	// Catalog & history
	actions               []proactive.Action
	actionIndex           map[string]int
	actionsRev            uint64
	history               []store.HistoryEntry
	histQuery             string
	histFilter            string // an action ID, or "" for all
	histActions           []store.HistoryAction
	histStarred           bool
	histListState         ui.ListState
	historyLoaded         bool
	historyDirty          bool
	histFiltersDirty      bool
	histFiltersActionsRev uint64
	histFilterLabels      []string
	histFilterIDs         []string

	// UI caches
	ignoredLoaded    bool
	ignoredRaw       string
	ignoredCache     []ignoredApp
	suggestionsRev   uint64
	pickerCache      pickerCacheEntry
	loginChecked     bool
	openAtLogin      bool
	magicInkDir      string
	magicInkDirReady bool

	// Floating trigger & decision state
	pillWin        *mygo.Window
	dropWin        *mygo.Window
	pillWidth      int
	dropHeight     int
	pillHovered    bool
	dropdownOpen   bool
	triggerPt      platform.Point
	triggerUpward  bool
	selection      proactive.SelectionContext
	selSuggestions []proactive.Suggestion
	pillPrimary        quickAction
	aiPickID           string
	decideTask         kernel.Task
	captureTask        kernel.Task
	replaceTask        kernel.Task
	replaceTarget      uint64
	replaceHidden      bool
	dropAskDraft       string
	panelOwnsSelection bool

	// Canvas Run & Preview state
	activeTab      workbenchTab
	viewSource     bool
	editingSource  bool
	pickerIdx      int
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
	lastRunAction  *proactive.Action
	inputText      string
	lastInputHash  string
	suggestions    []proactive.Suggestion
	running        bool
	outputText     string
	outputErr      string
	outputNeedsKey bool
	elapsedMs      int
	showDiff       bool
	diffSpans      []detect.DiffSpan
	followupDraft  string
	focusRefine    bool
	conversation   []llm.Message
	calendarDraft  proactive.CalendarDraft
	hasCalendar    bool
	calendarResult platform.CalendarResult
	calendarErr    string
	wbWebView      shell.WebView
	wbWebViewHTML  string
	wbWidget       string // the widget wbWebView or wbApp shows, as the model wrote it
	wbState        string // what the user did in the versions of wbWidget before this one, or ""
	wbFormat       string // "openui" or "html"
	wbApp          *miniapp.App
	wbAppHeight    float32
	wbHost         *widgetHost
	deskTarget     string // the desktop widget being refined, or ""
	deskFolderDraft string
	deskFileDraft   string
	deskWatchDraft  bool
	pickTask        kernel.Task
	openDialog      func(mygo.OpenDialogOptions) ([]string, error) // optional test hook
	clipRead        func() string                                  // optional test hook for clipboard.read
	wbMarkdownOpts  markdown.Options

	// Settings Quick Actions editor state
	editing       bool
	editIsNew     bool
	editDraft     proactive.Action
	editErr       string
	liveTestInput string
	liveTestOut   string
	liveTestErr   string
	liveTestRun   bool
	liveTestTask  kernel.Task

	tray            *mygo.Tray
	trayTriggerItem *mygo.MenuItem
	ocrTask         kernel.Task

	permCheckedAt time.Time
	axTrusted     bool
	ocrTrusted    bool

	desk    []*deskWidget
	pinTask kernel.Task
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
		Description: "Turn any selected text into useful actions.",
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
	p.setDesk = kernel.NewSetting(c, "desktop-widgets", true)
	p.setTrigger = kernel.NewSetting(c, "selection-trigger", true)
	p.setAISuggest = kernel.NewSetting(c, "ai-smart-suggest", false)
	p.setDefaultReadOnly = kernel.NewSetting(c, "default-readonly-action", "translate")
	p.setDefaultEditable = kernel.NewSetting(c, "default-editable-action", "rewrite")
	p.setLangA = kernel.NewSetting(c, "translate-lang-a", "English")
	p.setLangB = kernel.NewSetting(c, "translate-lang-b", "Vietnamese")
	p.setIgnoredApps = kernel.NewSetting(c, "ignored-apps", "")

	p.customBaseDraft = p.setBaseURL.Get()
	p.customModel = p.setModel.Get()
	p.langADraft = p.setLangA.Get()
	p.langBDraft = p.setLangB.Get()

	p.reloadActions()
	if p.selectedAction == "" && len(p.actions) > 0 {
		p.selectedAction = p.actions[0].ID
	}
	p.historyDirty = true
	p.histFiltersDirty = true

	kernel.Contribute(c, shell.Pages, workbenchPageID, 0, shell.Page{
		Title:  func() string { return p.workbenchTitle() },
		Render: p.workbenchView,
	})
	kernel.Contribute(c, shell.Strip, "proactive.strip", 0, shell.View{
		Grow:   true,
		Render: p.stripView,
	})
	kernel.Contribute(c, settings.Sections, "proactive.general", 5, settings.Section{
		Title:  "General",
		Render: p.settingsGeneralView,
	})
	kernel.Contribute(c, settings.Sections, "proactive.provider", 10, settings.Section{
		Title:  "AI Provider",
		Render: p.settingsProviderView,
	})
	kernel.Contribute(c, settings.Sections, "proactive.actions", 15, settings.Section{
		Title:  "Quick Actions",
		Render: p.settingsActionsView,
	})

	p.registerCommands(c)

	if !p.headless && mygo.App.IsReady() {
		c.Post(func() {
			p.loadSecretKeyAsync()
			p.initTriggerSurfaces()
			p.initTray()
			p.restoreDesktop()
		})
	}
	return nil
}

func (p *Plugin) registerCommands(c *kernel.Context) {
	if p.bridge.SupportsNative() {
		kernel.Contribute(c, kernel.Commands, "proactive.trigger", 1, kernel.Command{
			Title:  "Trigger Koto",
			Menu:   "Actions",
			Keys:   []string{"cmd+shift+k"},
			Global: "cmd+shift+k",
			Run:    p.triggerFromShortcut,
		})
		kernel.Contribute(c, kernel.Commands, "proactive.ocr", 2, kernel.Command{
			Title:  "Scan Screen (OCR)…",
			Menu:   "Actions",
			Keys:   []string{"cmd+shift+o"},
			Global: "cmd+shift+o",
			Run:    p.startScreenOCR,
		})
	}
	if p.openDesk != nil {
		kernel.Contribute(c, kernel.Commands, "proactive.desktop", 7, kernel.Command{
			Title:  "Show or Hide Desktop Widgets",
			Menu:   "View",
			Global: "alt+shift+t",
			Run:    p.toggleDesktop,
		})
	}
	kernel.Contribute(c, kernel.Commands, "proactive.run", 3, kernel.Command{
		Title: "Run Action",
		Menu:  "Actions",
		Keys:  []string{"cmd+enter"},
		Run:   p.runWorkbenchCurrent,
	})
	kernel.Contribute(c, kernel.Commands, "proactive.diff", 5, kernel.Command{
		Title: "Toggle Word Diff",
		Menu:  "Actions",
		Keys:  []string{"cmd+d"},
		Run:   func() { p.showDiff = !p.showDiff },
	})
	kernel.Contribute(c, kernel.Commands, "proactive.speak", 6, kernel.Command{
		Title: "Speak Output",
		Menu:  "Actions",
		Keys:  []string{"cmd+s"},
		Run:   p.speakActive,
	})
	kernel.Contribute(c, kernel.Commands, "proactive.tab.run", 10, kernel.Command{
		Title: "Actions",
		Menu:  "View",
		Keys:  []string{"cmd+1"},
		Run:   func() { p.showTab(tabRun) },
	})
	kernel.Contribute(c, kernel.Commands, "proactive.tab.history", 11, kernel.Command{
		Title: "History",
		Menu:  "View",
		Keys:  []string{"cmd+2", "cmd+h"},
		Run:   func() { p.showTab(tabHistory) },
	})
}

func (p *Plugin) cleanupRuntime() {
	p.bridge.StopSpeaking()
	p.closeTriggerSurfaces()
	p.closeDesktop()
	if p.wbHost != nil {
		p.wbHost.dispose()
		p.wbHost = nil
	}
	if p.wbWebView != nil {
		p.wbWebView.Close()
		p.wbWebView = nil
	}
	if p.tray != nil {
		p.tray.Destroy()
		p.tray = nil
	}
}

// loadSecretKeyAsync reads the key in the Keychain, unless the environment has
// one. macOS asks the user again for each build that reads it, so that a
// development build is better off with OPENCODE_API_KEY.
func (p *Plugin) loadSecretKeyAsync() {
	if p.headless || envAPIKey() != "" || !mygo.App.IsReady() {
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
			return
		}
		if p.effectiveAPIKey() == "" {
			p.autoDetectOllama()
		}
	})
}

func (p *Plugin) saveSecretKey(key string) error {
	if envAPIKey() != "" {
		return errors.New("update OPENCODE_API_KEY and restart Koto to change the active key")
	}
	key = strings.TrimSpace(key)
	if p.headless || !mygo.App.IsReady() {
		p.apiKey = key
		return nil
	}
	svc := mygo.Secrets.Service(secretsService)
	if key == "" {
		err := svc.Delete(secretsKeyName)
		if err != nil && !errors.Is(err, mygo.ErrSecretNotFound) {
			return err
		}
	} else if err := svc.Set(secretsKeyName, []byte(key)); err != nil {
		return err
	}
	p.secretTask.Cancel()
	p.apiKey = key
	return nil
}

func (p *Plugin) saveDraftAPIKey() {
	if err := p.saveSecretKey(p.apiKeyDraft); err != nil {
		p.host.Toast(ui.Toast{Title: "Couldn't save API key", Description: err.Error(), Type: native.ToastError})
		return
	}
	p.apiKeyDraft = p.apiKey
	p.hasTestResult = false
}

func envAPIKey() string {
	return strings.TrimSpace(os.Getenv("OPENCODE_API_KEY"))
}

func (p *Plugin) effectiveAPIKey() string {
	if key := envAPIKey(); key != "" {
		return key
	}
	return strings.TrimSpace(p.apiKey)
}

func (p *Plugin) reloadActions() {
	list, err := p.db.ListActions()
	if err == nil {
		p.actions = list
		idx := make(map[string]int, len(list))
		for i, a := range list {
			idx[a.ID] = i
		}
		p.actionIndex = idx
		p.actionsRev++
		p.histFiltersDirty = true
	}
}

func (p *Plugin) recordActionUsage(id string) {
	_ = p.db.RecordUsage(id)
	if i, ok := p.actionIndex[id]; ok && i >= 0 && i < len(p.actions) && p.actions[i].ID == id {
		p.actions[i].UsageCount++
		p.actions[i].LastUsedAt = time.Now().Unix()
		return
	}
	for i := range p.actions {
		if p.actions[i].ID == id {
			p.actions[i].UsageCount++
			p.actions[i].LastUsedAt = time.Now().Unix()
			return
		}
	}
}

func (p *Plugin) reloadHistoryList() {
	list, err := p.db.SearchHistory(p.histQuery, p.histFilter, p.histStarred, 200)
	if err == nil {
		p.history = list
		p.historyLoaded = true
		p.historyDirty = false
	}
}

func (p *Plugin) reloadHistory() {
	if actions, err := p.db.HistoryActions(); err == nil {
		p.histActions = actions
		p.histFiltersDirty = true
		if !slices.ContainsFunc(actions, func(a store.HistoryAction) bool { return a.ID == p.histFilter }) {
			p.histFilter = ""
		}
	}
	p.reloadHistoryList()
}

var uiHistorySeq atomic.Uint64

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
	if p.actionIndex != nil {
		if i, ok := p.actionIndex[id]; ok && i >= 0 && i < len(p.actions) && p.actions[i].ID == id {
			return p.actions[i], true
		}
		return proactive.Action{}, false
	}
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
	sel := proactive.SelectionContext{
		Text:   p.inputText,
		Source: "canvas",
	}
	p.suggestions = p.computeSuggestions(sel)
	p.suggestionsRev++
}

func (p *Plugin) workbenchTitle() string {
	switch p.activeTab {
	case tabHistory:
		return "History"
	case tabRun:
		return "Koto"
	default:
		return "Koto"
	}
}

func (p *Plugin) openPath(task *kernel.Task, s proactive.Suggestion, done func(error)) {
	bridge := p.bridge
	kernel.Go(p.ctx, task, func(context.Context) (struct{}, error) {
		return struct{}{}, bridge.OpenPath(s.FilePath, s.FileLine)
	}, func(_ struct{}, err error) { done(err) })
}

// magicInkPath names a widget page's file, in a folder it makes if need be.
func (p *Plugin) magicInkPath(name string) (string, error) {
	dir := p.host.DataDir()
	if dir == "" {
		dir = os.TempDir()
	}
	sub := filepath.Join(dir, "magicink")
	if !p.magicInkDirReady || p.magicInkDir != sub {
		if err := os.MkdirAll(sub, 0o755); err != nil {
			return "", err
		}
		p.magicInkDir = sub
		p.magicInkDirReady = true
	}
	return filepath.Join(sub, name), nil
}

func (p *Plugin) writeMagicInkFile(name, htmlDoc string) (string, error) {
	path, err := p.magicInkPath(name)
	if err != nil {
		return "", err
	}
	return path, os.WriteFile(path, []byte(htmlDoc), 0o600)
}

const calendarImportMessage = "Finish importing the event in your calendar app."

func (p *Plugin) calendarFailedToast(d proactive.CalendarDraft, err error) {
	p.host.Toast(ui.Toast{Title: "Couldn't add " + d.Title, Description: err.Error(), Type: native.ToastError})
}

func (p *Plugin) confirmWorkbenchCalendar() {
	if !p.hasCalendar || p.calendarResult == platform.CalendarAdded || p.calTask != nil && p.calTask.Running() {
		return
	}
	d := p.calendarDraft
	p.calendarErr = ""
	p.calendarResult = platform.CalendarPending
	task := &kernel.Task{}
	p.calTask = task
	// An action change must let this handoff finish on its own task.
	bridge := p.bridge
	kernel.Go(p.ctx, task, func(ctx context.Context) (platform.CalendarResult, error) {
		return bridge.CreateCalendarEvent(ctx, d.Title, d.StartISO, d.EndISO, d.Notes)
	}, func(result platform.CalendarResult, err error) {
		p.finishCalendarSave(task, d, result, err)
		if err != nil {
			return
		}
		switch result {
		case platform.CalendarPending:
			return
		case platform.CalendarAdded:
			p.host.Toast(ui.Toast{Title: "Calendar event added", Description: d.Title, Type: native.ToastSuccess})
		case platform.CalendarImportOpened:
			p.host.Toast(ui.Toast{Title: "Calendar file opened", Description: calendarImportMessage, Type: native.ToastInfo})
		}
	})
}

// finishCalendarSave reports a save on the card that still holds its task.
func (p *Plugin) finishCalendarSave(task *kernel.Task, d proactive.CalendarDraft, result platform.CalendarResult, err error) {
	if task != p.calTask {
		if err != nil {
			p.calendarFailedToast(d, err)
		}
		return
	}
	if err != nil {
		p.calendarErr = err.Error()
		return
	}
	p.calendarResult = result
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

func (p *Plugin) startScreenOCR() {
	if !p.bridge.SupportsNative() {
		p.host.Toast(ui.Toast{Title: "Screen OCR is unavailable in this build", Type: native.ToastInfo})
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
		p.endSelection()
		p.setSource(text)
		p.showTab(tabRun)
	})
}

func (p *Plugin) speakActive() {
	text := p.outputText
	if strings.TrimSpace(text) == "" {
		return
	}
	if !p.bridge.Speak(text, "") {
		p.host.Toast(ui.Toast{Title: "Speech unavailable", Type: native.ToastInfo})
	}
}

const permissionCacheTTL = 2 * time.Second

func (p *Plugin) refreshPermissionsIfStale() {
	if p.permCheckedAt.IsZero() || time.Since(p.permCheckedAt) >= permissionCacheTTL {
		p.axTrusted = p.bridge.AccessibilityTrusted()
		p.ocrTrusted = p.bridge.ScreenCaptureTrusted()
		p.permCheckedAt = time.Now()
	}
}

func (p *Plugin) accessibilityTrusted() bool {
	p.refreshPermissionsIfStale()
	return p.axTrusted
}

func (p *Plugin) screenCaptureTrusted() bool {
	p.refreshPermissionsIfStale()
	return p.ocrTrusted
}

func (p *Plugin) invalidatePermissions() {
	p.permCheckedAt = time.Time{}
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
	// WidgetState is what the user did in the widget a follow-up replaces, or "".
	WidgetState string
}

// BuildLLMReq constructs a streaming llm.Request cleanly.
func BuildLLMReq(baseURL, apiKey, model string, msgs []llm.Message) llm.Request {
	return llm.Request{
		BaseURL:  baseURL,
		APIKey:   apiKey,
		Model:    model,
		Messages: msgs,
	}
}

func friendlyLLMError(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, llm.ErrMissingKey) {
		return "Missing API key. Add one in Settings → AI Provider or set OPENCODE_API_KEY."
	}
	if errors.Is(err, llm.ErrInvalidKey) {
		return "Invalid API key. Check your key in Settings → AI Provider."
	}
	if errors.Is(err, context.Canceled) {
		return "Cancelled."
	}
	return err.Error()
}
