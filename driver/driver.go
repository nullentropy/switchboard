package driver

import (
	"crypto/rand"
	"fmt"
	"io"
	"iter"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"switchboard/attach"
	"switchboard/host"
	"switchboard/repo"
)

type Driver interface {
	Launch(s Session) (*Proc, error)
	Send(s Session, text string, imgs []attach.Image) error
	Interrupt(s Session)
	Answer(s Session, a *Ask, allow, always bool, answers map[string]string, reason string)
	SetMode(s Session, mode string)
	SetEffort(s Session, effort string)
	History(s Session)
}

const Compacting = "Compacting"

type Steerer interface{ SteersMidTurn() }

type Session interface {
	Lock()
	Unlock()
	Event(fn func() bool)

	Config() Config
	Proc() *Proc
	SetThread(id string)
	SetHostProc(ref string)
	Dispatcher() bool

	Replaying() bool
	SetReplaying(on bool)
	LiveReplay() bool
	StashCodex(hasTurns bool) func()
	Stash() func()
	ForgetTools()

	Working() bool
	Background() bool
	Done() bool
	Doing() string
	SetDoing(act string)
	Turn() string
	SetTurn(id string)
	EffortSeen() string
	SetEffortSeen(effort string)
	SetCost(usd float64)
	SetContextUsed(tokens int)
	SetContextWindow(tokens int)

	Say(text string)
	Think()
	Live()
	ToolStart(id, name, summary, station string)
	ToolEnd(id, detail string, failed bool) bool
	Tool(id string) (name, text string, ok bool)
	SetDiff(id string, d []repo.FileDiff)
	SetQuestions(id string, qs []Question)
	SetBackground(id string)
	ShellCommand(id, cmd string)
	WidgetUse(id, name string, input map[string]any) bool
	WidgetResult(id, text string, failed bool) bool
	ReplayWidgetReplies(text string) string
	AddUser(text string, imgs []attach.Image)
	AddNote(text string)
	AddError(text string)
	Peer(name, body string)
	Ask(a Ask)
	DropAsks() []*Ask
	Consumed() bool
	TurnEnd(errText string)
	WaitLimit(errText string) bool
	Wake()
	Settle()
	ClearConversation()
	AdoptSession(id string)
	ChangesSoon()

	Sub(id string) *Sub
	Subs() iter.Seq2[string, *Sub]
	AddSub(s *Sub)
	SubStarted(s *Sub)
	DropSub(id string)

	Start(argv []string, onLine func([]byte)) (host.Proc, error)
	Exited(p *Proc, err error)
	Connected(on string) bool
	Host() host.Host
	Bin(name string) string
	CheckBin(name string) error
	ClaudeSignedIn() error
	LoginHint(agent, name, args, local string) string
	Terminal(script string) string
	MCPArgs() []string
	MCPURL() string
	Chrome() bool
	Instructions(tools bool) string
	Preferences() string
	NoteMemoryTool(has bool)
	Limits(l Limits)
	Transcript() (io.ReadCloser, error)
	Replay(lines []ReplayLine)
	Save()
}

type Config struct {
	ID, Host, Account, Cwd, Title string
	Mode, Model, Effort, Thread   string
	Launched, ReadOnly            bool
}

type Ask struct {
	ReqID       string
	Tool        string
	Summary     string
	Input       map[string]any
	Suggestions []any
	Questions   []Question
	CanAlways   bool
	raw         any
}

type Option struct {
	Label       string `json:"label"`
	Description string `json:"description"`
}

type Question struct {
	Question    string   `json:"question"`
	Header      string   `json:"header"`
	Options     []Option `json:"options"`
	MultiSelect bool     `json:"multiSelect"`
}

type Sub struct {
	ID       string
	TaskID   string
	Kind     string
	Desc     string
	Activity string
	Start    time.Time
	BG       bool
	Agent    string
	Out      string
	Cmd      string
}

type Limits struct {
	Five, Week             *float64
	FiveResets, WeekResets time.Time
}

func config(s Session) Config {
	s.Lock()
	defer s.Unlock()
	return s.Config()
}

func proc(s Session) *Proc {
	s.Lock()
	defer s.Unlock()
	return s.Proc()
}

func NewID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

var testCmd = regexp.MustCompile(`(?i)\b(test|tests|pytest|jest|vitest|mocha|rspec|spec|go vet|lint|eslint|tsc|mypy|cargo check|cargo clippy|make check|ruff|golangci)\b`)

func commandStation(cmd string) string {
	if testCmd.MatchString(cmd) {
		return "Test"
	}
	return "Run"
}

func ShortPath(p string) string {
	if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(p, home) {
		p = "~" + p[len(home):]
	}
	sep := string(filepath.Separator)
	parts := strings.Split(p, sep)
	if len(parts) > 4 {
		p = "…" + sep + strings.Join(parts[len(parts)-3:], sep)
	}
	return p
}

func OneLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i] + " …"
	}
	if r := []rune(s); len(r) > 160 {
		s = string(r[:160]) + "…"
	}
	return s
}
