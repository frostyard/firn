package installer

import (
	"context"
	"image/png"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/frostyard/firn/internal/progress"
	"github.com/frostyard/firn/internal/recipe"
)

// testQueue stands in for Window.Update: background work queues its state
// changes, and the test applies them on its own goroutine.
type testQueue struct {
	mu  sync.Mutex
	fns []func()
}

func (q *testQueue) post(fn func()) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.fns = append(q.fns, fn)
}

func (q *testQueue) drain() int {
	q.mu.Lock()
	fns := q.fns
	q.fns = nil
	q.mu.Unlock()
	for _, fn := range fns {
		fn()
	}
	return len(fns)
}

// newTestApp builds a demo app whose simulated delays are zero and whose
// background results arrive through a testQueue.
func newTestApp(t *testing.T, o Options) (*app, *testQueue) {
	t.Helper()
	o.Demo = true
	a, err := newApp(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.cleanup)
	a.be.(*demoBackend).pace = 0
	q := &testQueue{}
	// Window.Update would have the view follow what the work changed.
	a.post = func(fn func()) { q.post(func() { fn(); a.changed() }) }
	a.quit = func() { a.status = "quit" }
	a.quitApp = func() { a.status = "quit app" }
	return a, q
}

// ready loads the demo disks and the chosen image's preview synchronously.
func ready(t *testing.T, a *app) {
	t.Helper()
	disks, err := a.be.Disks(context.Background())
	a.setDisks(disks, err)
	a.setPreview(a.be.InspectCore(context.Background(), a.c.entry.Ref, a.c.entry.CosignPubKey))
}

// completeAnswers fills in everything the pages require.
func completeAnswers(a *app) {
	a.c.fullname, a.c.username = "Ada Lovelace", "ada"
	a.c.password, a.c.passwordConfirm = "correct horse battery staple", "correct horse battery staple"
	a.c.hostname = "frost01"
}

// recordEvents runs the demo install for the current choices and returns
// every event it emits.
func recordEvents(t *testing.T, a *app) []progress.Event {
	t.Helper()
	data, err := reviewBytes(a.c, a.machine.env.SecureBoot, a.session)
	if err != nil {
		t.Fatal(err)
	}
	l, err := recipe.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	var events []progress.Event
	emit := progress.EmitterFunc(func(e progress.Event) error {
		events = append(events, e)
		return nil
	})
	if err := a.be.Install(context.Background(), l, a.diskChoice, nil, emit); err != nil {
		t.Fatal(err)
	}
	return events
}

// snapshot renders the app's current state to dir/name.png when dir is set.
func snapshot(t *testing.T, a *app, dir, name string, dark bool, before func(tt *ui.Tester)) *ui.Tester {
	t.Helper()
	return snapshotSized(t, a, dir, name, dark, 1120, 760, before)
}

// snapshotHighContrast has snapshotSized set the desktop's high contrast, as
// a user's setting does (ui.Preferences.HighContrast); files get an "-hc"
// suffix. Only TestSnapshots sets it, and tests that use it do not run in
// parallel.
var snapshotHighContrast bool

// snapshotSized renders at a given window size.
func snapshotSized(t *testing.T, a *app, dir, name string, dark bool, width, height int, before func(tt *ui.Tester)) *ui.Tester {
	t.Helper()
	tt := ui.NewTester(a.view, float32(width), float32(height))
	if snapshotHighContrast {
		tt.SetPreferences(ui.Preferences{HighContrast: true})
	}
	tt.SetDark(dark)
	if before != nil {
		before(tt)
	}
	tt.Frame()
	tt.Advance(time.Second) // let color transitions from the first frame settle
	if dir == "" {
		return tt
	}
	suffix := "-light"
	if dark {
		suffix = "-dark"
	}
	if snapshotHighContrast {
		suffix += "-hc"
	}
	filename := name + suffix + ".png"
	if filter := os.Getenv("FIRN_GUI_SNAPSHOT_FILTER"); filter != "" {
		match, err := filepath.Match(filter, filename)
		if err != nil {
			t.Fatal(err)
		}
		if !match {
			return tt
		}
	}
	f, err := os.Create(filepath.Join(dir, filename))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
	return tt
}
