package tui

import (
	"context"
	"fmt"
	"os"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/frostyard/firn/internal/firstboot"
	"github.com/frostyard/firn/internal/progress"
)

func TestRunInstallWaitsForPreflightToUnwindOnParentStop(t *testing.T) {
	// RunInstall uses the real Tea program. Give it a terminal without
	// touching the caller's TTY or sending a process-wide signal.
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	var unlocked, number int32
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), syscall.TIOCSPTLCK, uintptr(unsafe.Pointer(&unlocked))); errno != 0 {
		t.Fatal(errno)
	}
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), syscall.TIOCGPTN, uintptr(unsafe.Pointer(&number))); errno != 0 {
		t.Fatal(errno)
	}
	slave, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", number), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer slave.Close()
	output, err := os.CreateTemp(t.TempDir(), "terminal-")
	if err != nil {
		t.Fatal(err)
	}
	defer output.Close()
	stdin, stdout := os.Stdin, os.Stdout
	os.Stdin, os.Stdout = slave, output
	defer func() { os.Stdin, os.Stdout = stdin, stdout }()

	parent, stop := context.WithCancel(t.Context())
	stop() // a stop can arrive before the progress view has started
	pipeline, cancel := context.WithCancel(t.Context())
	defer cancel()
	events := make(chan progress.Event, 1)
	stops := make(chan os.Signal, 1)
	producerDone := make(chan struct{})
	go func() {
		defer close(producerDone)
		defer close(events)
		timeout := time.NewTimer(3 * time.Second)
		defer timeout.Stop()
		select {
		case <-pipeline.Done():
			events <- progress.Error{Code: progress.CodeStepFailed, Message: "preflight unwound"}
		case <-timeout.C:
			t.Error("parent cancellation was not passed to the pipeline")
			stops <- os.Interrupt // allow the view to close on failure
		}
	}()
	result, err := RunInstall(parent, events, cancel, nil, stops, 1, firstboot.Options{})
	cancel()
	<-producerDone
	if err != nil || !result.StoppedEarly || result.ErrorMessage != "preflight unwound" {
		t.Fatalf("RunInstall returned before reading the pipeline outcome: result=%+v err=%v", result, err)
	}
}
