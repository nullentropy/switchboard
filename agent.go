package main

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"switchboard/attach"
	"switchboard/driver"
	"switchboard/host"
	"switchboard/repo"
	"switchboard/widget"
)

type State int

const (
	Ended State = iota
	Starting
	Working
	NeedsYou
	Done
	Failed
	Interrupted
	Waiting
	Background
)

func (s State) String() string {
	if s == Starting {
		return "Starting"
	}
	return stateWords[groupOf(s)]
}

func (a *Agent) lastState() string {
	if a.stopAsked {
		return "stopped"
	}
	switch a.State {
	case Working, Starting:
		return "interrupted"
	case Interrupted:
		if a.Meta.Last == "background" {
			return "background"
		}
		return "interrupted"
	case Background:
		return "background"
	case NeedsYou, Done:
		return "ready"
	case Failed:
		return "failed"
	case Waiting:
		return "waiting"
	case Ended:
		if a.stopped {
			return "stopped"
		}
	}
	return a.Meta.Last
}

func restoredState(last string) State {
	switch last {
	case "interrupted", "background":
		return Interrupted
	case "failed":
		return Failed
	case "waiting":
		return Waiting
	case "stopped":
		return Ended
	}
	return Done
}

type EntryKind int

const (
	EntryUser EntryKind = iota
	EntryAssistant
	EntryTool
	EntryError
	EntryNote
	EntryWidget
)

type Entry struct {
	ID        string
	Kind      EntryKind
	Text      string
	Tool      string
	Detail    string
	Failed    bool
	BG        bool
	Rev       int
	Start     time.Time
	End       time.Time
	Widget    *widget.Widget
	Answer    *widget.Answer
	Images    []attach.Image
	Diff      []repo.FileDiff
	Questions []driver.Question
	From      string
	At        time.Time
	joined    bool
}

func userLine(e Entry) string {
	switch n := len(e.Images); {
	case n == 1:
		return strings.TrimSpace(e.Text + " [1 image]")
	case n > 1:
		return strings.TrimSpace(fmt.Sprintf("%s [%d images]", e.Text, n))
	}
	return e.Text
}

type Pending struct {
	driver.Ask
	decide   func(allow bool)
	concerns []*Pending
	screened bool
}

type Queued struct {
	updateKey string
	canSteer  bool
	edited    bool
	Sending   bool
	ID        int
	Text      string
	From      string
	Editing   bool
	Images    []attach.Image
}

type Meta struct {
	ID           string            `json:"id"`
	Provider     string            `json:"provider,omitempty"`
	Thread       string            `json:"thread,omitempty"`
	Title        string            `json:"title"`
	Cwd          string            `json:"cwd"`
	Host         string            `json:"host,omitempty"`
	Account      string            `json:"account,omitempty"`
	HostProc     string            `json:"hostProc,omitempty"`
	Cloud        *CloudRef         `json:"cloud,omitempty"`
	Model        string            `json:"model,omitempty"`
	Effort       string            `json:"effort,omitempty"`
	Mode         string            `json:"mode"`
	Parent       string            `json:"parent,omitempty"`
	Goal         string            `json:"goal,omitempty"`
	Repo         string            `json:"repo,omitempty"`
	Worktree     string            `json:"worktree,omitempty"`
	WorkBranch   string            `json:"workBranch,omitempty"`
	Base         string            `json:"base,omitempty"`
	SetupIgnored []string          `json:"setupIgnored,omitempty"`
	Checkpoints  []string          `json:"checkpoints,omitempty"`
	Created      time.Time         `json:"created"`
	Launched     bool              `json:"launched"`
	Last         string            `json:"last,omitempty"`
	ResumeAt     time.Time         `json:"resumeAt,omitzero"`
	Notes        []Note            `json:"notes,omitempty"`
	Dismissed    []Note            `json:"dismissed,omitempty"`
	NotesHidden  bool              `json:"notesHidden,omitempty"`
	PinsDropped  []string          `json:"pinsDropped,omitempty"`
	Review       *ReviewRef        `json:"review,omitempty"`
	Comments     []Comment         `json:"comments,omitempty"`
	Cost         *float64          `json:"cost,omitempty"`
	TurnBy       string            `json:"turnBy,omitempty"`
	Touched      map[string]string `json:"touched,omitempty"`
	Tools        map[string]string `json:"tools,omitempty"`
	Brief        string            `json:"brief,omitempty"`
	Prompt       string            `json:"prompt,omitempty"`
	Held         bool              `json:"held,omitempty"`
	Origins      map[string]string `json:"origins,omitempty"`
	Operator     string            `json:"operator,omitempty"`
	Unreflected  bool              `json:"unreflected,omitempty"`
	Archived     time.Time         `json:"archived,omitzero"`
	Seen         time.Time         `json:"seen,omitzero"`
	Finished     time.Time         `json:"finished,omitzero"`
}

type Agent struct {
	hub *Hub
	drv driver.Driver

	rewrites map[string]string
	mu       sync.Mutex
	Meta     Meta
	State    State
	Activity string
	Branch   string
	Entries  []Entry
	Pending  []*Pending
	Cost     float64
	TurnFrom time.Time
	Err      string

	finish       *finishStatus
	finishCancel context.CancelFunc
	finishRev    int

	queue    []Queued
	queueID  int
	steering *codexBatch
	editing  int
	unread   [][]Queued
	opening  bool
	turnMsgs []Queued

	appliedDispatcherPreference string

	extraArgs func() []string

	p          *driver.Proc
	procModel  string
	procPrefs  string
	effortSeen string
	toolIdx    map[string]int
	reading    map[string]bool
	toolEndAt  time.Time

	costBase, procCost float64
	costUnknown        bool
	ctxUsed, ctxWindow int
	replaying          bool
	historyDue         bool
	codexPreview       *codexPreview
	replayEnded        bool
	lastAt             time.Time
	station            string
	demoAsked          bool
	subs               map[string]*driver.Sub
	subOrder           []string
	stopped            bool
	stopAsked          bool
	lastAtQuit         string
	liveReplay         bool
	sendAfterStop      bool
	replayDeny         []*Pending
	askedFrom          State
	turn               string
	marks              []Mark
	note               string
	cleared            int
	revised            int
	replied            *replyLine
	resetting          bool
	widgets            map[string]int
	pinDone            map[string]time.Time
	widgetUses         map[string]map[string]any
	claimed            bool
	settingUp          bool
	startNote          string
	conflicts          []string
	conflictsInto      string
	idleFrom           time.Time
	compacting         bool
	idleCompacted      bool
	refl               *reflection
	memTool            bool
	files              fileState
	cloud              cloudState
}

type fileState struct {
	edited   map[string]bool
	claims   repo.Claims
	shell    shellLines
	rev      int
	live     liveSet
	overlaps overlapMemo
	changed  changedCount
	editing  bool
}

type cloudState struct {
	at            string
	seen          map[string]bool
	open          []cloudTool
	echo          []string
	next, tipNext time.Time
}

type Mark struct {
	At    time.Time
	Phase string
}

func background(subs []driver.Sub) []driver.Sub {
	var out []driver.Sub
	for _, s := range subs {
		if s.BG {
			out = append(out, s)
		}
	}
	return out
}

func workCounts(subs []driver.Sub) string {
	n := map[string]int{}
	for _, s := range subs {
		n[s.Kind]++
	}
	var parts []string
	for _, k := range []string{"agent", "command", "monitor"} {
		switch {
		case n[k] == 1:
			parts = append(parts, "1 "+k)
		case n[k] > 1:
			parts = append(parts, fmt.Sprintf("%d %ss", n[k], k))
		}
	}
	return strings.Join(parts, ", ")
}

func waitingOn(subs []driver.Sub) string {
	if c := workCounts(background(subs)); c != "" {
		return "Waiting on " + c
	}
	return ""
}

type Status struct {
	Meta           Meta
	State          State
	Activity       string
	Branch         string
	Pending        []*Pending
	Queued         []Queued
	Cost           float64
	CostUnknown    bool
	TurnFrom       time.Time
	LastAt         time.Time
	Err            string
	Station        string
	Subs           []driver.Sub
	Marks          []Mark
	CtxUsed        int
	CtxWindow      int
	Cleared        int
	ReportedEffort string
	Conflicts      []string
	ConflictsInto  string
	Finish         *finishStatus
	EntryCount     int
	Reply          string
	Steps          []toolStep
	Unseen         bool
	Latest         latestOutput
	Pins           []Entry
	replied        *replyLine
}

type Snapshot struct {
	Status
	Entries []Entry
}

func newAgent(h *Hub, m Meta) *Agent {
	a := &Agent{hub: h, Meta: m, State: Ended, toolIdx: map[string]int{}}
	a.drv = driverFor(m.Provider)
	if h != nil && h.demo {
		a.drv = demoDriver{}
	}
	if m.Cost != nil {
		a.Cost, a.costBase = *m.Cost, *m.Cost
	} else {
		a.costUnknown = m.Launched
	}
	if m.Provider == "codex" || m.Provider == "gemini" || m.Cloud != nil {
		a.costUnknown = true
	}
	a.Meta.Cost = nil
	return a
}

func (m Meta) copied() Meta {
	if m.Cloud != nil {
		c := *m.Cloud
		m.Cloud = &c
	}
	return m
}

func (a *Agent) meta() Meta {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.Meta.copied()
}

func (a *Agent) savedMeta() Meta {
	m := a.Meta.copied()
	if !a.costUnknown {
		c := a.Cost
		m.Cost = &c
	}
	return m
}

type spend struct {
	known          float64
	some, unknowns bool
}

func (s *spend) add(snap Status) {
	if snap.CostUnknown {
		s.unknowns = true
		return
	}
	s.known += snap.Cost
	s.some = true
}

func shownCost(s Status) string {
	if s.CostUnknown || s.Cost <= 0 {
		return ""
	}
	return fmt.Sprintf("$%.2f", s.Cost)
}

func (s spend) unknown() bool { return s.unknowns && !s.some }

func (s spend) String() string {
	switch {
	case s.unknown():
		return ""
	case s.unknowns:
		return fmt.Sprintf("$%.2f+", s.known)
	}
	return fmt.Sprintf("$%.2f", s.known)
}

func (a *Agent) changed() {
	a.mu.Lock()
	a.markPhase()
	save := false
	if a != a.hub.Dispatcher && !a.hub.quitting.Load() {
		if l := a.lastState(); l != a.Meta.Last {
			a.Meta.Last, save = l, true
		}
	}
	a.mu.Unlock()
	a.hub.notify(a)
	if save {
		go a.hub.save()
	}
}

func (a *Agent) markPhase() {
	ph := ""
	switch a.State {
	case NeedsYou:
		ph = "You"
	case Working, Starting:
		ph = a.station
		if ph == "" {
			ph = "Think"
		}
	}
	if n := len(a.marks); n > 0 && a.marks[n-1].Phase == ph {
		return
	}
	if len(a.marks) == 0 && ph == "" {
		return
	}
	a.marks = append(a.marks, Mark{time.Now(), ph})
	if len(a.marks) > 400 {
		a.marks = a.marks[len(a.marks)-300:]
	}
}

func (a *Agent) Snapshot() Snapshot {
	a.mu.Lock()
	defer a.mu.Unlock()
	return Snapshot{Status: a.status(), Entries: append([]Entry(nil), a.Entries...)}
}

func (a *Agent) Status() Status {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.status()
}

type entryAt struct {
	i int
	e Entry
}

type entryDelta struct {
	cleared, revised, total int
	changed                 []entryAt
	from                    int
	added                   []Entry
}

func (a *Agent) revise(i int) {
	a.Entries[i].Rev++
	a.revised++
}

func (a *Agent) entriesSince(cleared, revised int, revs []int) entryDelta {
	a.mu.Lock()
	defer a.mu.Unlock()
	d := entryDelta{cleared: a.cleared, revised: a.revised, total: len(a.Entries), from: min(len(revs), len(a.Entries))}
	switch {
	case cleared != a.cleared:
		d.from = 0
	case revised != a.revised:
		for i := range d.from {
			if a.Entries[i].Rev != revs[i] {
				d.changed = append(d.changed, entryAt{i, a.Entries[i]})
			}
		}
	}
	d.added = append(d.added, a.Entries[d.from:]...)
	return d
}

func (a *Agent) entry(i int) (Entry, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if i < 0 || i >= len(a.Entries) {
		return Entry{}, false
	}
	return a.Entries[i], true
}

func (a *Agent) status() Status {
	act := a.Activity
	if a.refl != nil && a.busy() {
		act = "Reflecting"
	}
	if r := lastReply(a.Entries); a.replied == nil || a.replied.text != r {
		a.replied = &replyLine{text: r}
	}
	return Status{
		Meta: a.Meta.copied(), State: a.State, Activity: act, Branch: a.Branch,
		Pending: append([]*Pending(nil), a.Pending...),
		Cost:    a.Cost, CostUnknown: a.costUnknown, TurnFrom: a.TurnFrom, LastAt: a.lastAt, Err: a.Err, Station: a.station, Subs: a.subList(),
		Marks: append([]Mark(nil), a.marks...), CtxUsed: a.ctxUsed, CtxWindow: a.ctxWindow,
		Cleared: a.cleared, Queued: a.queued(), ReportedEffort: a.effortSeen, Conflicts: a.conflicts, ConflictsInto: a.conflictsInto,
		Finish:     a.finishSnap(),
		EntryCount: len(a.Entries), Reply: a.replied.text, replied: a.replied, Steps: lastSteps(a.Entries),
		Unseen: unseenSince(a.Entries, a.Meta.Seen), Latest: latestOutputOf(a.Entries),
		Pins: a.pins(time.Now()),
	}
}

func (a *Agent) queued() []Queued {
	var out []Queued
	if b := a.steering; b != nil {
		out = slices.Clone(b.msgs)
		for i := range out {
			out[i].Sending = true
		}
	}
	out = append(out, a.queue...)
	for i := range out {
		out[i].Editing = out[i].ID == a.editing
	}
	return out
}

func (a *Agent) ClearConversation() {
	a.Entries = nil
	a.codexPreview = nil
	a.historyDue = false
	a.toolIdx = map[string]int{}
	a.widgets = nil
	a.pinDone = nil
	if !a.replaying {
		a.Meta.PinsDropped = nil
	}
	a.cleared++
	a.resetting = true
}

func (a *Agent) AdoptSession(id string) {
	if !a.resetting || id == "" {
		return
	}
	a.resetting = false
	if old := a.Meta.ID; id != old {
		a.Meta.ID = id
		go func() {
			moveShellClaims(a.hub, old, id)
			a.hub.save()
		}()
	}
}

func (a *Agent) needHistory() {
	if !a.historyDue || a.replaying {
		return
	}
	a.historyDue = false
	st, act, at := a.State, a.Activity, a.lastAt
	a.drv.History(a)
	a.State, a.Activity = st, act
	if at.After(a.lastAt) {
		a.lastAt = at
	}
}

func (a *Agent) addEntry(e Entry) int {
	a.needHistory()
	if !a.replaying {
		a.lastAt = time.Now()
		e.At = a.lastAt
	}
	if e.Kind == EntryUser && e.From == "" {
		e.From = messageOrigin(a.Meta, e.Text, a.saidBefore)
	}
	a.Entries = append(a.Entries, e)
	return len(a.Entries) - 1
}

func (a *Agent) fail(err error) {
	a.mu.Lock()
	a.unread = nil
	a.State = Failed
	a.Err = err.Error()
	a.addEntry(Entry{Kind: EntryError, Text: err.Error()})
	a.mu.Unlock()
	a.changed()
}

func (a *Agent) Send(text string) { a.SendFrom(text, "") }

func (a *Agent) busy() bool { return a.State.busy() }

func (a *Agent) steers() bool {
	_, ok := a.drv.(driver.Steerer)
	return ok
}

func (a *Agent) steerable() bool {
	return a.steers() && a.State == Working && a.p != nil && !a.compacting && len(a.Pending) == 0 &&
		a.editing == 0 && !a.stopAsked && !a.waitsForHost()
}

func (a *Agent) Consumed() bool {
	if len(a.unread) == 0 {
		return false
	}
	a.turnMsgs = append(a.turnMsgs, a.unread[0]...)
	a.unread = a.unread[1:]
	a.opening = false
	by := turnSource(a.turnMsgs)
	if by == "" || by == a.Meta.TurnBy {
		return false
	}
	a.Meta.TurnBy = by
	return true
}

func (a *Agent) enqueue(text, from string) { a.enqueueWith(text, from, nil) }

func (a *Agent) enqueueWith(text, from string, imgs []attach.Image) {
	a.queueID++
	a.queue = append(a.queue, Queued{ID: a.queueID, Text: text, From: from, Images: imgs})
}

func (a *Agent) queueMessage(msg Queued, denyPending bool) (bool, *Pending, *codexBatch) {
	text := strings.TrimSpace(msg.Text)
	a.wakeHost(a.meta().Host)
	a.mu.Lock()
	waiting := a.blockingPrompt(denyPending)
	held := text != "" && (a.steering != nil || a.refl != nil || (a.busy() && !a.steerable()) || a.editing != 0 || waiting != nil || a.waitsForHost())
	var batch *codexBatch
	if held {
		a.enqueue(text, msg.From)
		if _, codex := a.drv.(*driver.Codex); codex && msg.From == "dispatcher" && a.Meta.Cloud == nil {
			q := &a.queue[len(a.queue)-1]
			q.updateKey, q.canSteer = msg.updateKey, msg.canSteer
			a.replacePendingUpdate()
			if msg.canSteer {
				batch = a.claimCodexBatch()
			}
		}
	}
	a.mu.Unlock()
	if held {
		a.changed()
	}
	return held, waiting, batch
}

func (a *Agent) blockingPrompt(denyPending bool) *Pending {
	var hold *Pending
	for _, p := range a.Pending {
		if len(p.Questions) > 0 {
			return p
		}
		if !denyPending && hold == nil {
			hold = p
		}
	}
	return hold
}

func turnSource(msgs []Queued) string {
	var user, disp, sb, scr, ses bool
	for _, q := range msgs {
		switch {
		case q.From == "dispatcher":
			disp = true
		case q.From == "switchboard":
			sb = true
		case strings.HasPrefix(q.From, "script:"):
			scr = true
		case strings.HasPrefix(q.From, sessionOrigin):
			ses = true
		default:
			user = true
		}
	}
	switch {
	case user && disp:
		return "user and dispatcher"
	case scr:
		return "script"
	case user:
		return "user"
	case disp:
		return "dispatcher"
	case ses:
		return "session"
	case sb:
		return "switchboard"
	}
	return ""
}

func userFrom(from string) string {
	if from == "dispatcher" || from == "switchboard" || strings.HasPrefix(from, "script:") || strings.HasPrefix(from, sessionOrigin) {
		return from
	}
	return "user"
}

const originKeyMax = 64

func originKey(text string) string {
	if len(text) <= originKeyMax {
		return text
	}
	sum := sha256.Sum256([]byte(text))
	return "sha256:" + hex.EncodeToString(sum[:16])
}

func shortOrigins(by map[string]string) map[string]string {
	if len(by) == 0 {
		return by
	}
	out := make(map[string]string, len(by))
	for text, from := range by {
		out[originKey(text)] = from
	}
	return out
}

func (m Meta) notedOrigin(text string, earlier func(string) int) string {
	if len(m.Origins) == 0 {
		return ""
	}
	each := strings.Split(m.Origins[originKey(text)], "\n")
	if len(each) == 1 {
		return each[0]
	}
	if n := earlier(text); n < len(each) {
		return each[n]
	}
	return ""
}

func messageOrigin(m Meta, text string, earlier func(string) int) string {
	if o := m.notedOrigin(text, earlier); o != "" {
		return o
	}
	if strings.HasPrefix(text, "[switchboard]") {
		return "switchboard"
	}
	if reportsToDispatcher(m.Parent) && m.Brief != "" && text == m.Brief {
		return m.Parent
	}
	return ""
}

func (a *Agent) saidBefore(text string) int {
	n := 0
	for i := range a.Entries {
		if a.Entries[i].Kind == EntryUser && a.Entries[i].Text == text {
			n++
		}
	}
	return n
}

func (a *Agent) noteOrigins(said []Queued, send string) {
	if len(said) == 0 {
		return
	}
	from := userFrom(said[0].From)
	for _, q := range said {
		if userFrom(q.From) != from {
			from = "user"
		}
	}
	own := from
	if cmp.Or(messageOrigin(Meta{Parent: a.Meta.Parent, Brief: a.Meta.Brief}, send, nil), "user") == from {
		own = ""
	}
	key := originKey(send)
	was, known := a.Meta.Origins[key]
	next := was + "\n" + own
	switch {
	case !known && own == "", known && was == from:
		return
	case !known:
		next = strings.Repeat("\n", a.saidBefore(send)) + own
	case !strings.Contains(was, "\n"):
		next = strings.Repeat(was+"\n", max(a.saidBefore(send), 1)) + own
	}
	origins := maps.Clone(a.Meta.Origins)
	if origins == nil {
		origins = map[string]string{}
	}
	origins[key] = next
	a.Meta.Origins = origins
}

func (a *Agent) ClearQueued(id int) {
	a.mu.Lock()
	for _, q := range a.queue {
		if q.ID == id && q.From == "widget" {
			a.unanswerWidgets(q.Text)
		}
	}
	a.dropQueued(id)
	a.mu.Unlock()
	a.changed()
	a.flush()
}

func (a *Agent) dropQueued(id int) {
	for i, q := range a.queue {
		if q.ID == id {
			a.queue = append(a.queue[:i:i], a.queue[i+1:]...)
			break
		}
	}
	if a.editing == id {
		a.editing = 0
	}
}

func (a *Agent) BeginEdit(id int) (string, bool) {
	a.mu.Lock()
	defer a.changed()
	defer a.mu.Unlock()
	for _, q := range a.queue {
		if q.ID == id && q.From != "widget" {
			a.editing = id
			return q.Text, true
		}
	}
	return "", false
}

func (a *Agent) SwitchEdit(from, to int) (string, bool) {
	a.mu.Lock()
	for _, q := range a.queue {
		if q.ID == to && q.From != "widget" {
			a.editing = to
			a.mu.Unlock()
			a.changed()
			return q.Text, true
		}
	}
	if a.editing == from {
		a.editing = 0
	}
	a.mu.Unlock()
	a.changed()
	go a.flush()
	return "", false
}

func (a *Agent) EndEdit(id int, text string, save bool) {
	text = strings.TrimSpace(text)
	a.mu.Lock()
	if a.editing == id {
		a.editing = 0
	}
	if save && text == "" && !slices.ContainsFunc(a.queue, func(q Queued) bool { return q.ID == id && len(q.Images) > 0 }) {
		a.dropQueued(id)
	}
	for i := range a.queue {
		if save && a.queue[i].ID == id {
			a.queue[i].Text = text
			a.queue[i].updateKey = ""
			a.queue[i].canSteer = false
			a.queue[i].edited = true
		}
	}
	a.mu.Unlock()
	a.changed()
	a.flush()
}

func (a *Agent) SendNow(text string) bool { return a.SendNowImages(text, nil) }

func (a *Agent) interruptQueued() bool {
	a.mu.Lock()
	live := a.busy() && a.p != nil && !a.compacting && a.refl == nil && !a.stopAsked &&
		a.editing == 0 && len(a.Pending) == 0 && len(a.queue) > 0 && (a.steering == nil || !a.steering.completed)
	d := a.drv
	a.mu.Unlock()
	if live {
		d.Interrupt(a)
	}
	return live
}

func (a *Agent) SendNowImages(text string, imgs []attach.Image) bool {
	text = strings.TrimSpace(text)
	a.mu.Lock()
	if text != "" || len(imgs) > 0 {
		a.enqueueWith(text, "", imgs)
	}
	a.editing = 0
	live := a.busy() && a.p != nil && !a.compacting && a.refl == nil
	a.mu.Unlock()
	a.changed()
	if live {
		a.drv.Interrupt(a)
		return true
	}
	a.SendFrom("", "")
	return false
}

func (a *Agent) waitsForHost() bool {
	if a.Meta.Host == "" || a.Meta.Cloud != nil {
		return false
	}
	if a.p == nil && a.Meta.HostProc != "" {
		return true
	}
	return hostState(a.Meta.Host) != host.Connected
}

func (a *Agent) wakeHost(on string) {
	if on != "" && suspended(on) {
		go a.hub.wakeIdle(on)
	}
}

func (a *Agent) flushQueued() {
	a.mu.Lock()
	ready := (!a.busy() || a.steerable()) && a.editing == 0 && len(a.queue) > 0 && !a.waitsForHost() && !a.stopAsked && !a.settingUp
	a.mu.Unlock()
	if ready {
		a.SendFrom("", "")
	}
}

func (a *Agent) flush() {
	a.mu.Lock()
	if len(a.queue) > 0 && a.queue[0].canSteer && a.State == Working {
		goal := a.Meta.Goal
		a.mu.Unlock()
		if capped, _ := a.hub.goalCapped(goal); capped {
			return
		}
		a.mu.Lock()
		if batch := a.claimCodexBatch(); batch != nil {
			a.mu.Unlock()
			go a.deliverQueuedSteer(batch)
			return
		}
	}
	ready := (a.State == Done || a.State == Background || a.steerable()) && a.editing == 0 && len(a.queue) > 0
	a.mu.Unlock()
	if ready {
		a.SendFrom("", "")
	}
}

func (a *Agent) SendFrom(text, from string) { a.deliver(text, from, nil) }

func (a *Agent) SendImages(text string, imgs []attach.Image) { a.deliver(text, "", imgs) }

type delivery struct {
	goal       string
	msgs, said []Queued
	send       string
	imgs       []attach.Image
	steer      bool
	running    bool
	toolsMoved bool
	reflecting bool
	old        *driver.Proc
	declined   []*Pending
}

func (a *Agent) deliver(text, from string, imgs []attach.Image) {
	if a.hub != nil && a == a.hub.Dispatcher {
		a.hub.placeDispatcher()
	}
	text = a.outgoing(text, from)
	a.wakeHost(a.meta().Host)
	if a.meta().Cloud != nil {
		a.deliverCloud(text, imgs)
		return
	}
	d, ok := a.claimTurn(text, from, imgs)
	if !ok {
		return
	}
	if d.steer {
		a.changed()
		a.checkpoint(d.said)
		if err := a.drv.Send(a, d.send, d.imgs); err != nil {
			a.fail(err)
		}
		return
	}
	a.run(d)
}

func (a *Agent) outgoing(text, from string) string {
	text = strings.TrimSpace(text)
	if text != "" && (from == "" || from == "dispatcher") && a.hub != nil && a != a.hub.Dispatcher {
		if t := a.hub.scripts.rewrite(a, text, from); t != text {
			a.mu.Lock()
			if a.rewrites == nil {
				a.rewrites = map[string]string{}
			}
			a.rewrites[t] = text
			a.mu.Unlock()
			text = t
		}
	}
	if text != "" && from != "switchboard" && !strings.HasPrefix(text, "[switchboard]") {
		a.mu.Lock()
		if a.Meta.Prompt == "" {
			a.Meta.Prompt = text
		}
		a.mu.Unlock()
	}
	return text
}

func (a *Agent) deliverCloud(text string, imgs []attach.Image) {
	if len(imgs) > 0 {
		a.mu.Lock()
		a.addEntry(Entry{Kind: EntryError, Text: "A cloud session takes text only; the images were not sent."})
		a.mu.Unlock()
		a.changed()
	}
	if text == "" {
		return
	}
	if err := a.hub.cloudSend(a, text); err != nil {
		a.mu.Lock()
		a.addEntry(Entry{Kind: EntryError, Text: err.Error()})
		a.mu.Unlock()
		a.changed()
	}
}

func (a *Agent) claimTurn(text, from string, imgs []attach.Image) (delivery, bool) {
	has := text != "" || len(imgs) > 0
	a.mu.Lock()
	goal := a.Meta.Goal
	a.mu.Unlock()
	capped, why := a.hub.goalCapped(goal)
	prefs := a.Preferences()
	a.mu.Lock()
	a.claimed = false
	if has && a.refl != nil {
		a.enqueueWith(text, from, imgs)
		a.mu.Unlock()
		a.changed()
		return delivery{}, false
	}
	stopping := a.p != nil && a.stopAsked
	steer := a.steerable()
	if !steer && (a.steering != nil || a.busy() || a.settingUp || a.editing != 0 || (from == "dispatcher" && a.blockingPrompt(true) != nil) || a.waitsForHost() || stopping) {
		if has {
			a.enqueueWith(text, from, imgs)
			if stopping {
				a.sendAfterStop = true
			}
		}
		a.mu.Unlock()
		if has {
			a.changed()
		}
		return delivery{}, false
	}
	msgs, kept := a.due(steer)
	if has {
		msgs = append(msgs, Queued{Text: text, From: from, Images: imgs})
	}
	if len(msgs) == 0 {
		a.mu.Unlock()
		return delivery{}, false
	}
	if capped && turnSource(msgs) == "dispatcher" {
		if has {
			a.enqueueWith(text, from, imgs)
		}
		a.mu.Unlock()
		a.changed()
		go a.hub.report(a, "did not start your message because "+why)
		return delivery{}, false
	}
	a.queue = kept
	a.Meta.Held = false
	d := delivery{goal: goal, msgs: msgs, steer: steer, running: true}
	var texts []string
	texts, d.said, d.imgs = turnParts(msgs)
	if !steer {
		d.old, d.running, d.toolsMoved = a.procForTurn(prefs)
	}
	d.send = strings.Join(texts, "\n\n")
	if a.note != "" {
		d.send, a.note = a.note+"\n\n"+d.send, ""
	}
	a.noteOrigins(d.said, d.send)
	if steer {
		for i, q := range d.said {
			a.addEntry(Entry{Kind: EntryUser, Text: q.Text, Images: q.Images, From: userFrom(q.From), joined: i > 0})
		}
		a.unread = append(a.unread, msgs)
	} else {
		a.begin(&d)
	}
	a.mu.Unlock()
	return d, true
}

func (a *Agent) due(steer bool) (msgs, kept []Queued) {
	for _, q := range a.queue {
		if (steer && q.From == "widget") || (a.refl != nil && q.ID != a.refl.prompt) {
			kept = append(kept, q)
		} else {
			msgs = append(msgs, q)
		}
	}
	return msgs, kept
}

func turnParts(msgs []Queued) (texts []string, said []Queued, imgs []attach.Image) {
	for _, q := range msgs {
		if q.Text != "" {
			texts = append(texts, q.Text)
		}
		imgs = append(imgs, q.Images...)
		if q.From != "widget" {
			said = append(said, q)
		}
	}
	return texts, said, imgs
}

func (a *Agent) procForTurn(prefs string) (old *driver.Proc, running, toolsMoved bool) {
	if a.p != nil && (a.procModel != a.Meta.Model || a.procPrefs != prefs) && a.State != NeedsYou && !a.hasBackground() {
		old, a.p = a.p, nil
		a.costBase += a.procCost
		a.procCost = 0
	}
	running = a.p != nil
	if !running {
		a.procPrefs = prefs
		toolsMoved = a.noteToolChanges()
	}
	return old, running, toolsMoved
}

func (a *Agent) begin(d *delivery) {
	if !d.running {
		a.stopped, a.stopAsked = false, false
		a.procModel = a.Meta.Model
		a.effortSeen = ""
		a.unread = nil
	}
	if a.steers() {
		a.unread = append(a.unread, d.msgs)
		a.opening = true
	}
	a.turnMsgs = nil
	a.State = Starting
	a.Meta.TurnBy = turnSource(d.msgs)
	a.Meta.Unreflected = a.Meta.Operator != ""
	d.reflecting = a.refl != nil
	d.declined = a.Pending
	a.Pending = nil
	for i, q := range d.said {
		a.addEntry(Entry{Kind: EntryUser, Text: q.Text, Images: q.Images, From: userFrom(q.From), joined: i > 0})
	}
	a.Activity = "Starting"
	a.TurnFrom = time.Now()
	a.Err = ""
	a.Meta.ResumeAt = time.Time{}
}

func (a *Agent) run(d delivery) {
	if d.toolsMoved {
		go a.hub.save()
	}
	if !d.reflecting {
		a.hub.reopenGoal(d.goal)
	}
	if d.old != nil {
		d.old.Stop()
	}
	a.changed()
	a.checkpoint(d.said)
	if !d.running && !a.launch() {
		return
	}
	if len(d.declined) > 0 {
		reason := declineReason(d.msgs)
		for _, p := range d.declined {
			if p.decide != nil {
				p.decide(false)
				continue
			}
			a.drv.Answer(a, &p.Ask, false, false, nil, reason)
		}
	}
	a.mu.Lock()
	a.State = Working
	a.Activity = "Thinking"
	a.station = "Think"
	a.mu.Unlock()
	a.changed()
	if err := a.drv.Send(a, d.send, d.imgs); err != nil {
		a.fail(err)
		return
	}
	a.flush()
}

func (a *Agent) launch() bool {
	if a == a.hub.Dispatcher {
		if err := a.hub.pickDispatcher(); err != nil {
			a.fail(err)
			return false
		}
	}
	p, err := a.drv.Launch(a)
	if err != nil {
		a.fail(err)
		return false
	}
	a.mu.Lock()
	a.p = p
	if !a.Meta.Launched {
		a.Meta.Launched = true
		go a.hub.save()
	}
	a.mu.Unlock()
	return true
}

func (a *Agent) checkpoint(said []Queued) {
	if a == a.hub.Dispatcher || len(said) == 0 {
		return
	}
	a.mu.Lock()
	c := a.hub.checkoutOf(a.Meta)
	a.mu.Unlock()
	seq := 0
	if c != nil {
		seq = c.bump()
	}
	cp := a.takeCheckpoint()
	if c != nil {
		c.settle(seq, cp, time.Time{})
	}
	a.mu.Lock()
	first := firstCheckpoint(a.Meta.Checkpoints) == ""
	a.Meta.Checkpoints = append(a.Meta.Checkpoints, cp)
	a.mu.Unlock()
	go a.hub.save()
	if first && cp != "" {
		a.hub.refreshChanges(a)
	}
}

func declineReason(msgs []Queued) string {
	var user, disp []string
	for _, q := range msgs {
		switch {
		case q.Text == "":
		case q.From == "dispatcher":
			disp = append(disp, q.Text)
		default:
			user = append(user, q.Text)
		}
	}
	var b strings.Builder
	if len(user) > 0 {
		b.WriteString("The user declined this. To tell you how to proceed, the user said:\n" + strings.Join(user, "\n\n"))
	} else {
		b.WriteString("Switchboard's dispatcher, an agent and not the user, declined this.")
	}
	if len(disp) > 0 {
		b.WriteString("\n\nTo tell you how to proceed, the dispatcher said:\n" + strings.Join(disp, "\n\n"))
	}
	return b.String()
}

func (a *Agent) takeCheckpoint() string {
	a.mu.Lock()
	m := a.Meta
	a.mu.Unlock()
	if a == a.hub.Dispatcher || m.Repo == "" || !a.hub.chores.enter() {
		return ""
	}
	defer a.hub.chores.leave()
	sha, err := checkpoint(m.Host, m.Cwd, checkpointRef(m.ID, len(m.Checkpoints)))
	if err != nil {
		log.Printf("checkpoint %s: %v", m.Title, err)
		return ""
	}
	return sha
}

func (a *Agent) Restore(n int, before string) error {
	a.mu.Lock()
	m, st := a.Meta, a.State
	a.mu.Unlock()
	if st == Working || st == Starting || st == NeedsYou {
		return fmt.Errorf("wait for the turn to finish, or interrupt it, before restoring files")
	}
	if n < 0 || n >= len(m.Checkpoints) || m.Checkpoints[n] == "" {
		return fmt.Errorf("there is no checkpoint for that message")
	}
	if err := restoreCheckpoint(m.Host, m.Cwd, m.Checkpoints[n]); err != nil {
		return err
	}
	a.mu.Lock()
	a.note = "[switchboard] The user restored the files in this folder to how they were just before their message \"" + driver.OneLine(before) + "\". Every change made after that point, by you or anyone else, is gone. Check the files again before relying on what you did since."
	a.addEntry(Entry{Kind: EntryNote, Text: "Files restored to before “" + driver.OneLine(before) + "”"})
	a.mu.Unlock()
	a.changed()
	a.hub.refreshChanges(a)
	return nil
}

func (a *Agent) running() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.p != nil
}

func (a *Agent) Interrupt() {
	if a.running() {
		a.drv.Interrupt(a)
	}
}

func (a *Agent) Stop() {
	if a.hub == nil {
		a.halt()
		return
	}
	a.hub.wrapUp(a, "stopped", a.halt, true)
}

func (a *Agent) halt() {
	a.mu.Lock()
	p := a.p
	a.stopped, a.stopAsked = true, true
	a.Meta.ResumeAt = time.Time{}
	a.Meta.Held = false
	idle := p == nil && a.State != Ended
	if idle {
		a.State = Ended
		a.Activity = ""
	}
	var away pendingCleanup
	if ref := a.Meta.HostProc; ref != "" && a.hub != nil && hostState(a.Meta.Host) != host.Connected {
		away = pendingCleanup{Meta: a.Meta, Proc: ref}
		a.Meta.HostProc = ""
	}
	a.mu.Unlock()
	if away.Proc != "" {
		a.hub.queueCleanup(away)
	}
	if p != nil {
		p.Stop()
	}
	if idle || away.Proc != "" {
		a.changed()
	}
}

func (a *Agent) release() {
	a.mu.Lock()
	p := a.p
	a.stopped = true
	a.mu.Unlock()
	if p != nil {
		p.CloseInput()
	}
}

func (a *Agent) SetMode(mode string) error {
	a.mu.Lock()
	on, cwd, root := a.Meta.Host, a.Meta.Cwd, a.Meta.Repo
	a.mu.Unlock()
	var err error
	if root != "" {
		err = a.hub.checkPolicyModeAt(on, root, mode)
	} else {
		err = a.hub.checkPolicyMode(on, cwd, mode)
	}
	if err != nil {
		return err
	}
	a.mu.Lock()
	if a.Meta.readOnly() && mode != "plan" {
		a.mu.Unlock()
		return nil
	}
	a.Meta.Mode = mode
	a.mu.Unlock()
	go a.hub.save()
	if a.running() {
		a.drv.SetMode(a, mode)
	}
	a.changed()
	return nil
}

func (a *Agent) Answer(reqID string, allow, always bool, answers map[string]string) bool {
	return a.resolve(reqID, allow, always, answers, "")
}

func (a *Agent) Withdraw(reqID string) bool {
	return a.resolve(reqID, false, false, nil, withdrawnAskReason)
}

func (a *Agent) resolve(reqID string, allow, always bool, answers map[string]string, reason string) bool {
	a.mu.Lock()
	if a.Meta.Cloud != nil {
		a.mu.Unlock()
		return false
	}
	var p *Pending
	for i, q := range a.Pending {
		if q.ReqID == reqID {
			p = q
			a.Pending = append(a.Pending[:i:i], a.Pending[i+1:]...)
			break
		}
	}
	if p == nil {
		a.mu.Unlock()
		return false
	}
	betweenTurns := false
	if len(a.Pending) == 0 && a.State == NeedsYou {
		betweenTurns = a.askedFrom == Background || a.askedFrom == Done
		if betweenTurns {
			a.State, a.Activity = Background, ""
			a.Settle()
		} else {
			a.State = Working
			a.Activity = "Thinking"
		}
	}
	a.mu.Unlock()
	a.changed()
	if p.decide != nil {
		p.decide(allow)
	} else {
		a.drv.Answer(a, &p.Ask, allow, always, answers, reason)
	}
	a.flush()
	if a.hub != nil && len(p.Questions) > 0 {
		a.hub.withdrawAsksAbout(p)
	}
	return true
}

func (a *Agent) Event(fn func() bool) {
	a.mu.Lock()
	changed := fn()
	if len(a.Pending) > 0 {
		if a.State != NeedsYou {
			a.askedFrom = a.State
		}
		a.State = NeedsYou
		if len(a.Pending[0].Questions) > 0 {
			a.Activity = "Has a question"
		} else {
			a.Activity = strings.TrimSpace("Wants to run " + a.Pending[0].Tool)
		}
	}
	a.mu.Unlock()
	if changed {
		a.changed()
	}
}

func (a *Agent) Live() {
	if a.State == Starting {
		a.State = Working
	}
}

func (a *Agent) Say(text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	a.addEntry(Entry{Kind: EntryAssistant, Text: text})
	a.Activity = "Writing"
	a.Live()
}

func (a *Agent) Think() {
	a.Activity = "Thinking"
	if !a.replaying {
		a.station = "Think"
	}
	a.Live()
}

func (a *Agent) ToolStart(id, name, summary, station string) {
	e := Entry{ID: id, Kind: EntryTool, Tool: name, Text: summary}
	if !a.replaying {
		e.Start = time.Now()
	}
	a.toolIdx[id] = a.addEntry(e)
	a.Activity = strings.TrimSpace(name + " " + summary)
	if station == "Run" || station == "Test" {
		a.shellStart(id, summary)
	}
	if station == "Read" && !a.replaying {
		if a.reading == nil {
			a.reading = map[string]bool{}
		}
		a.reading[id] = true
	}
	if !a.replaying {
		a.station = station
	}
	a.Live()
}

func (a *Agent) ToolEnd(id, detail string, failed bool) bool {
	i, ok := a.toolIdx[id]
	if !ok {
		return false
	}
	a.Entries[i].Detail = trimLines(detail, 12, 1200)
	a.Entries[i].Failed = failed
	if !a.Entries[i].Start.IsZero() {
		a.Entries[i].End = time.Now()
	}
	a.revise(i)
	if a.State == Working {
		a.Activity = "Thinking"
	}
	if !a.replaying {
		read := a.reading[id]
		delete(a.reading, id)
		a.toolEndAt = time.Now()
		a.shellEnd(id)
		if !read {
			a.hub.changesSoon(a)
		}
	}
	return true
}

func (a *Agent) claim(d []repo.FileDiff) {
	a.files.rev++
	for _, f := range d {
		p := joinOn(a.Meta.Host, a.Meta.Cwd, f.Path)
		a.files.claims.Add(p, 0, "")
		for _, l := range f.Changed {
			a.files.claims.Add(p, l.Kind, l.Text)
		}
	}
}

func (a *Agent) SetDiff(id string, d []repo.FileDiff) {
	if i, ok := a.toolIdx[id]; ok && len(d) > 0 {
		a.Entries[i].Diff = d
		a.claim(d)
		if !a.replaying {
			if a.files.edited == nil {
				a.files.edited = map[string]bool{}
			}
			for _, f := range d {
				a.files.edited[f.Path] = true
			}
			a.files.rev++
			a.hub.changesSoon(a)
		}
	}
}

const readOnlyRefusal = "This conversation is read-only. Switchboard refused this without asking the user. Do not try to change files or run commands; answer from what you can read."

func (a *Agent) ask(p *Pending) {
	if a.Meta.readOnly() && len(p.Questions) == 0 {
		if a.replaying {
			a.replayDeny = append(a.replayDeny, p)
			return
		}
		go a.drv.Answer(a, &p.Ask, false, false, nil, readOnlyRefusal)
		return
	}
	if len(p.Questions) == 0 && !a.replaying && !p.screened && a.hub != nil && a != a.hub.Dispatcher && a.hub.scripts.has("before", "permission-request") {
		p.screened = true
		go a.screenAsk(p)
		return
	}
	a.Pending = append(a.Pending, p)
	if !a.replaying {
		go a.hub.alert(a)
		if a == a.hub.Dispatcher && len(p.Questions) > 0 {
			go a.hub.linkDispatcherAsk(p)
		}
	}
}

func (a *Agent) screenAsk(p *Pending) {
	if why := a.hub.scripts.screenAsk(a, p); why != "" {
		a.mu.Lock()
		a.addEntry(Entry{Kind: EntryNote, Text: "Your script denied " + promptLine(p) + ": " + why})
		a.mu.Unlock()
		a.changed()
		a.drv.Answer(a, &p.Ask, false, false, nil, "The user's script denied this: "+why)
		return
	}
	a.Event(func() bool {
		a.ask(p)
		return true
	})
}

func (a *Agent) TurnEnd(errText string) {
	if b := a.steering; b != nil && a.p == b.proc && a.turn == b.turn {
		b.completed, b.turnError = true, errText
		return
	}
	if errText != "" {
		a.addEntry(Entry{Kind: EntryError, Text: errText})
	}
	a.shellDrop()
	compacted := a.compacting
	a.compacting = false
	if !compacted {
		a.idleFrom, a.idleCompacted = clock(), false
	}
	a.State = Done
	a.Activity = ""
	a.Pending = nil
	a.station = ""
	a.turn = ""
	a.turnMsgs = nil
	a.clearSubs()
	if a.hasBackground() {
		a.State = Background
	}
	if a.opening && len(a.unread) > 0 {
		a.unread = a.unread[1:]
	}
	a.opening = false
	if a.replaying {
		a.replayEnded = true
		return
	}
	go a.refreshBranch()
	if cmp.Or(a.Meta.Provider, "claude") == "claude" {
		go a.hub.wantUsage()
	}
	if len(a.files.edited) > 0 {
		go a.noteEdits(slices.Collect(maps.Keys(a.files.edited)))
		a.files.edited = nil
		a.files.rev++
	}
	if len(a.unread) > 0 {
		a.opening = true
		a.State, a.Activity, a.station = Working, "Thinking", "Think"
		a.TurnFrom = time.Now()
		a.Meta.TurnBy = turnSource(slices.Concat(a.unread...))
		if a.editing == 0 && len(a.queue) > 0 {
			go a.flush()
		}
		return
	}
	if a.editing == 0 && len(a.queue) > 0 {
		go a.flush()
		return
	}
	if compacted {
		go a.hub.flushReports()
		return
	}
	if a.State == Background {
		if userTurn(a.Meta.TurnBy) {
			return
		}
		go a.hub.report(a, "finished its turn"+turnByReport[a.Meta.TurnBy]+", "+strings.ToLower(waitingOn(a.subList())))
		return
	}
	a.Meta.Finished = clock()
	go a.hub.save()
	go a.hub.done(a)
}

func (a *Agent) hasBackground() bool {
	for _, s := range a.subs {
		if s.BG {
			return true
		}
	}
	return false
}

func (a *Agent) Wake() {
	if a.State != Done && a.State != Background {
		return
	}
	a.State = Working
	a.Activity = "Thinking"
	a.TurnFrom = time.Now()
	a.Meta.TurnBy = "background"
	a.turnMsgs = nil
}

func (a *Agent) Settle() {
	if a.State == Background && !a.hasBackground() {
		a.State = Done
	}
}

func (a *Agent) Exited(p *driver.Proc, err error) {
	a.mu.Lock()
	if a.p != p {
		a.mu.Unlock()
		return
	}
	between := a.State == Done && len(a.Pending) == 0
	background := a.State == Background
	a.p = nil
	a.unread, a.turnMsgs = nil, nil
	a.Meta.HostProc = ""
	a.compacting = false
	a.effortSeen = ""
	a.station = ""
	a.turn = ""
	a.subs, a.subOrder = nil, nil
	a.costBase += a.procCost
	a.procCost = 0
	a.Pending = nil
	a.Activity = ""
	if p.Reaped() && !a.stopped {
		what := "between turns"
		if between {
			a.State = Done
		} else {
			a.State, what = Interrupted, "in the middle of its turn"
			if a.Meta.Last != "background" {
				a.Meta.Last = "interrupted"
			}
		}
		a.addEntry(Entry{Kind: EntryNote, Text: "The helper on " + hostLabel(a.Meta.Host) + " ended the agent " + what + " after it was quiet for its limit while Switchboard was away. A message resumes it."})
		if a.State == Interrupted {
			a.hub.noteInterrupted(a)
		}
	} else if p.Lost() && !a.stopped && between {
		a.State = Done
	} else if p.Lost() && !a.stopped {
		a.State = Interrupted
		what := "this turn"
		switch {
		case background:
			a.Meta.Last, what = "background", "its background work"
		case a.Meta.Last != "background":
			a.Meta.Last = "interrupted"
		}
		a.addEntry(Entry{Kind: EntryNote, Text: "The connection to " + hostLabel(a.Meta.Host) + " dropped, which ended " + what})
		a.hub.noteInterrupted(a)
	} else if err != nil && !a.stopped {
		a.State = Failed
		a.Err = strings.TrimSpace(p.Stderr())
		if a.Err == "" {
			a.Err = err.Error()
		}
		a.addEntry(Entry{Kind: EntryError, Text: providerName(a.Meta.Provider) + " exited: " + a.Err})
	} else {
		a.State = Ended
	}
	waiting := len(a.queue) > 0 && a.sendAfterStop
	a.sendAfterStop = false
	if waiting {
		a.stopAsked = false
	}
	a.mu.Unlock()
	a.changed()
	if waiting {
		go a.flushQueued()
	}
}

func (a *Agent) subList() []driver.Sub {
	var out []driver.Sub
	for _, id := range a.subOrder {
		if s, ok := a.subs[id]; ok {
			out = append(out, *s)
		}
	}
	return out
}

func (a *Agent) DropSub(id string) {
	if s := a.subs[id]; s != nil && a.hub != nil {
		a.hub.scripts.event("sub-finished", a, map[string]any{"kind": kwv(s.Kind), "desc": s.Desc})
	}
	delete(a.subs, id)
	a.subOrder = slices.DeleteFunc(a.subOrder, func(x string) bool { return x == id })
}

func (a *Agent) clearSubs() {
	for id, s := range a.subs {
		if !s.BG {
			delete(a.subs, id)
		}
	}
	a.subOrder = slices.DeleteFunc(a.subOrder, func(id string) bool { return a.subs[id] == nil })
}

func (a *Agent) refreshBranch() {
	if !a.hub.chores.enter() {
		return
	}
	defer a.hub.chores.leave()
	a.mu.Lock()
	needRepo, on, cwd := a.Meta.Repo == "", a.Meta.Host, a.Meta.Cwd
	a.mu.Unlock()
	if needRepo {
		if root := repoRoot(on, cwd); root != "" {
			a.mu.Lock()
			a.Meta.Repo = root
			a.mu.Unlock()
		}
	}
	b, err := opsOn(on).Branch(cwd)
	if err != nil {
		return
	}
	a.mu.Lock()
	meta := a.Meta
	a.mu.Unlock()
	conflicts, _ := mergeConflicts(meta)
	into := ""
	if len(conflicts) > 0 {
		into, _ = opsOn(on).Branch(meta.Repo)
	}
	a.mu.Lock()
	same := a.Branch == b && slices.Equal(a.conflicts, conflicts) && a.conflictsInto == into
	a.Branch, a.conflicts, a.conflictsInto = b, conflicts, into
	a.mu.Unlock()
	if !same {
		a.changed()
	}
}

func expandTabs(ln string) string {
	if !strings.Contains(ln, "\t") {
		return ln
	}
	var b strings.Builder
	col := 0
	for _, r := range ln {
		if r == '\t' {
			n := 8 - col%8
			b.WriteString(strings.Repeat(" ", n))
			col += n
			continue
		}
		b.WriteRune(r)
		col++
	}
	return b.String()
}

func nthNewline(s string, n int) int {
	at := 0
	for ; n > 0; n-- {
		i := strings.IndexByte(s[at:], '\n')
		if i < 0 {
			return -1
		}
		at += i + 1
	}
	return at - 1
}

func trimLines(s string, lines, chars int) string {
	s = strings.TrimRight(s, "\n ")
	cut := false
	if i := nthNewline(s, lines); i >= 0 {
		s, cut = s[:i], true
	}
	n := 0
	for i := range s {
		if n > chars {
			s = s[:i]
			break
		}
		n++
	}
	ls := strings.Split(s, "\n")
	for i, ln := range ls {
		ls[i] = expandTabs(ln)
	}
	s = strings.Join(ls, "\n")
	if r := []rune(s); len(r) > chars {
		s, cut = string(r[:chars]), true
	}
	if cut {
		s += "\n…"
	}
	return s
}
