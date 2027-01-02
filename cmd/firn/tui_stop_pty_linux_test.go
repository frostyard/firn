package firn

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

const probeStopHint = "Installer stopped. From a shell, run firn to start it again."

func TestTUIStopOnSerialPTY(t *testing.T) {
	for _, tc := range []struct{ phase, ready string }{
		{"wizard", "choose a keyboard layout"},
		{"setup-error", "unsupported machine"},
	} {
		t.Run(tc.phase+" SIGTERM", func(t *testing.T) {
			p := startStopPTY(t, tc.phase, tc.ready)
			p.signalStop()
			p.expect(probeStopHint)
			p.exitFailure("FIRN-EXIT: context canceled")
		})
	}
	t.Run("preflight Ctrl+C", func(t *testing.T) {
		p := startStopPTY(t, "preflight", "stop-probe-preflight")
		p.send("\x03")
		p.expect(probeStopHint)
		p.exitFailure("FIRN-EXIT: installer stopped")
		if strings.Contains(p.transcript.String(), "work started after stop") {
			t.Fatal("preflight cancellation started the write step")
		}
	})
	t.Run("writing split arrow then Ctrl+C", func(t *testing.T) {
		p := startStopPTY(t, "writing", "stop-probe-writing")
		p.send("\x1b") // first read of an Up arrow on serial
		p.expectSilence("cleaning up")
		p.send("[A")
		p.expectSilence("cleaning up")
		p.send("\x03")
		p.expect("cleaning up")
		p.expect("step stop-probe-writing: context canceled")
		p.expectSilence("FIRN-EXIT:") // keyboard cancellation holds the outcome
		p.send("\r")
		p.exitFailure("FIRN-EXIT: install failed at stop-probe-writing")
	})
	t.Run("writing SIGTERM exits after cleanup", func(t *testing.T) {
		p := startStopPTY(t, "writing", "stop-probe-writing")
		p.signalStop()
		p.expect("cleaning up")
		p.expect("Closing the installer.")
		p.exitFailure("FIRN-EXIT: install failed at stop-probe-writing")
	})
	t.Run("key SIGTERM asks before stopping", func(t *testing.T) {
		const recoveryKey = "cbdefghi jklnrtuv vutrnlkj ihgfedbc"
		p := startStopPTY(t, "key", recoveryKey)
		p.send("\x1b") // at the paused key, Esc only opens the question
		p.expect("Stop without saving the recovery key?")
		p.send("n")
		p.expect("I have saved it")
		p.signalStop()
		p.expect("Stop without saving the recovery key?")
		p.send("\r") // cannot acknowledge or stop while the question is up
		p.expectSilence("FIRN-EXIT:")
		p.send("n")
		p.expect("I have saved it")
		p.signalStop()
		p.expect("Stop without saving the recovery key?")
		mark := p.transcript.Len()
		p.send("y")
		p.exitFailure("FIRN-EXIT: install failed at luks-format")
		if strings.Contains(p.transcript.String()[mark:], recoveryKey) {
			t.Fatal("key repeated after confirmation")
		}
	})
}

type stopPTY struct {
	t          *testing.T
	cmd        *exec.Cmd
	master     *os.File
	transcript strings.Builder
	pending    []byte
	replied    bool
}

func startStopPTY(t *testing.T, phase, ready string) *stopPTY {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NONBLOCK|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = master.Close() })
	var number, unlocked int32
	ptyIoctl(t, master, syscall.TIOCSPTLCK, unsafe.Pointer(&unlocked))
	ptyIoctl(t, master, syscall.TIOCGPTN, unsafe.Pointer(&number))
	// Linux's struct winsize: rows, columns, xpixel, ypixel.
	size := [4]uint16{24, 80, 0, 0}
	ptyIoctl(t, master, syscall.TIOCSWINSZ, unsafe.Pointer(&size))
	slave, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", number), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer slave.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestTUIStopProbe$")
	cmd.Env = append(os.Environ(), "TERM=vt220", "FIRN_TEST_STOP_PHASE="+phase, "GOMAXPROCS=1")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if err := cmd.Start(); err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		if cmd.ProcessState == nil {
			_ = cmd.Wait()
		}
	})
	p := &stopPTY{t: t, cmd: cmd, master: master}
	p.expect(ready)
	return p
}

func ptyIoctl(t *testing.T, f *os.File, request uintptr, value unsafe.Pointer) {
	t.Helper()
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), request, uintptr(value)); errno != 0 {
		t.Fatal(errno)
	}
}

func (p *stopPTY) send(s string) {
	p.t.Helper()
	if _, err := p.master.Write([]byte(s)); err != nil {
		p.t.Fatal(err)
	}
}

func (p *stopPTY) signalStop() {
	p.t.Helper()
	if err := p.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		p.t.Fatal(err)
	}
}

func (p *stopPTY) expect(s string) {
	p.t.Helper()
	if err := p.readTo(s, 4*time.Second); err != nil {
		p.t.Fatalf("waiting for %q: %v\n%s", s, err, p.transcript.String())
	}
}

func (p *stopPTY) expectSilence(s string) {
	p.t.Helper()
	if err := p.readTo(s, 200*time.Millisecond); !errors.Is(err, os.ErrDeadlineExceeded) {
		p.t.Fatalf("expected to stay on screen without %q, got %v\n%s", s, err, p.transcript.String())
	}
}

func (p *stopPTY) readTo(s string, timeout time.Duration) error {
	if err := p.master.SetReadDeadline(time.Now().Add(timeout)); err != nil {
		return err
	}
	var buf [8192]byte
	for {
		if i := bytes.Index(p.pending, []byte(s)); i >= 0 {
			p.pending = p.pending[i+len(s):]
			return nil
		}
		n, err := p.master.Read(buf[:])
		p.transcript.Write(buf[:n])
		p.pending = append(p.pending, buf[:n]...)
		// Reply to the terminal's background and cursor queries even when
		// serial output splits an escape sequence across reads.
		if !p.replied && bytes.Contains(p.pending, []byte("\x1b[6n")) {
			p.replied = true
			p.send("\x1b]11;rgb:0000/0000/0000\x1b\\\x1b[1;1R")
		}
		if err != nil {
			return err
		}
	}
}

func (p *stopPTY) exitFailure(msg string) {
	p.t.Helper()
	p.expect(msg)
	var status *exec.ExitError
	if err := p.cmd.Wait(); !errors.As(err, &status) || status.ExitCode() != 1 {
		p.t.Fatalf("want status 1 (kiosk Restart=on-failure), got %v\n%s", err, p.transcript.String())
	}
	var termios syscall.Termios
	ptyIoctl(p.t, p.master, syscall.TCGETS, unsafe.Pointer(&termios))
	const cooked = syscall.ICANON | syscall.ISIG | syscall.ECHO
	if termios.Lflag&cooked != cooked || !strings.Contains(p.transcript.String(), "\x1b[?25h") {
		p.t.Fatal("stop did not restore the terminal")
	}
}
