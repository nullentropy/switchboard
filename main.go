package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	caution "github.com/nullentropy/caution"
	"github.com/nullentropy/caution/native"

	"switchboard/host"
	"switchboard/platform"
	"switchboard/update"
)

func main() {
	addr := flag.String("addr", "", `serve browsers on this address, such as ":8790" (127.0.0.1 unless a host is given), instead of opening a window`)
	claudeBin := flag.String("claude", "", "path to the claude binary (default: from PATH)")
	codexBin := flag.String("codex", "", "path to the codex binary (default: from PATH)")
	geminiBin := flag.String("gemini", "", "path to the gemini binary (default: from PATH)")
	statePath := flag.String("state", defaultStatePath(), "where the session list and settings are kept")
	demo := flag.Bool("demo", false, "fill the window with pretend sessions, to look at the UI; nothing is saved")
	demoN := flag.Int("demo-sessions", 7, "how many pretend sessions -demo starts")
	defaultUI := flag.Bool("default-ui", false, "use the default interface for this run instead of the saved one (holding Shift at launch does the same on macOS and Windows)")
	galleryDir := flag.String("gallery", "", "check the theme and animation files in this gallery folder, write its index.json, and exit")
	flag.Parse()
	if *galleryDir != "" {
		if err := buildGalleryIndex(*galleryDir); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	platform.PrepareApp()

	bins := map[string]string{"claude": *claudeBin, "codex": *codexBin, "gemini": *geminiBin}
	if *demo {
		*statePath = ""
		bins = map[string]string{"claude": "true", "codex": "true", "gemini": "true"}
	}
	link := linkArg(flag.Args())
	if *statePath != "" {
		if link != "" && sendLink(*statePath, link) {
			return
		}
		defer lockState(*statePath).Close()
	}
	if !*demo {
		go host.EndOrphanMasters()
	}
	hub := newHub(bins, *statePath)
	var flushWindow func()
	if !*demo {
		startUpdates(hub, &flushWindow)
	}
	hub.bootUI(*defaultUI || platform.ShiftHeld())
	go hub.loadCodexModels()
	go hub.loadClaudeModels()
	if !*demo {
		if err := hub.pickDispatcher(); err != nil {
			log.Print(err)
		}
		go hub.watchAgents()
	}
	if *demo {
		hub.runDemo(*demoN)
	} else {
		go hub.watchIdleHosts()
		go hub.watchCloud()
		go hub.watchWake()
		go hub.watchLoad()
		go hub.watchLimits()
		setCompactAfter()
		go hub.watchIdle()
	}
	if err := hub.startMCP(); err != nil {
		log.Fatalf("start the dispatcher's tool server: %v", err)
	}
	hub.Dispatcher.extraArgs = hub.dispatcherMCPArgs
	if !*demo {
		go hub.applyHosts()
		go hub.readCodexLimits("")
		go hub.watchUsage()
	}
	hub.flushReports()
	if *demo {
		hub.openLink(link)
	} else {
		hub.startLinks(*statePath, link)
	}
	time.AfterFunc(uiStartGrace, hub.uiStarted)
	defer hosts.closeAll()
	defer hub.StopAll()
	go func() {
		sig := make(chan os.Signal, 1)
		signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
		<-sig
		hub.StopAll()
		hosts.closeAll()
		os.Exit(0)
	}()

	if *addr == "" || native.InBundle() {
		caution.ServeClient()
		windowed = true
		mount := mountView(hub, runtime.GOOS == "darwin")
		saved := hub.Settings()
		win := &windowSaver{hub: hub}
		flushWindow = win.flush
		w, h := windowSize(saved)
		err := native.Run(mount, native.Options{Title: "Switchboard", W: w, H: h, Maximized: saved.Maximized,
			OnWindow: win.note, AppID: "switchboard", CustomTitlebar: runtime.GOOS == "darwin", TitlebarStyle: "tall"})
		win.flush()
		if err != nil {
			log.Print(err)
		}
		return
	}

	b, err := newBrowserServer(*addr)
	if err != nil {
		log.Fatalf("-addr %s: %v", *addr, err)
	}
	log.Printf("switchboard listening; open %s", b.url())
	log.Fatal(b.serve(mountView(hub, false)))
}

// platform.Relaunch starts the new process just before this one exits, so
// the old one can still hold the lock.
const lockWait = 2 * time.Second

func lockState(statePath string) *os.File {
	dir := filepath.Dir(statePath)
	path := filepath.Join(dir, "lock")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		log.Printf("lock %s: %v", path, err)
		return nil
	}
	f, err := platform.LockFile(path, lockWait)
	if errors.Is(err, platform.ErrLocked) {
		holder, _ := os.ReadFile(path)
		log.Fatalf("another Switchboard (pid %s) is already running on %s; exiting", strings.TrimSpace(string(holder)), dir)
	}
	if err != nil {
		log.Printf("lock %s: %v", path, err)
	}
	return f
}

func defaultStatePath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "switchboard", "state.json")
}

func startUpdates(hub *Hub, flushWindow *func()) {
	u := update.New(version, filepath.Join(filepath.Dir(defaultStatePath()), "update"))
	u.Progress = hub.updateProgress
	if _, ok := update.ParseTag(u.Version); !ok {
		return
	}
	root, exe, err := update.InstallRoot()
	if err != nil {
		log.Printf("update: find the install: %v", err)
		return
	}
	if ok, err := u.AtLaunch(hub.Settings().UpdatesOff, root); err != nil {
		log.Printf("update: %v", err)
	} else if ok {
		log.Printf("update: installed, relaunching")
		if err := platform.Relaunch(exe); err != nil {
			log.Printf("update: relaunch: %v", err)
		}
	}
	hub.updater = &u
	hub.restart = func() error {
		ok, err := u.InstallStaged(root)
		if err != nil {
			return err
		}
		if !ok {
			return errors.New("no update is ready")
		}
		if *flushWindow != nil {
			(*flushWindow)()
		}
		hub.StopAll()
		return platform.Relaunch(exe)
	}
	go hub.watchUpdates(u)
}
