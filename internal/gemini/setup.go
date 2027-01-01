package gemini

import (
	"context"
	"errors"
	"os"
	"time"
)

// Steps of turning Gemini on.
const (
	Off         = "off"
	Downloading = "downloading"
	SigningIn   = "signing"
	Ready       = "ready"
	SignedOut   = "signed_out" // or the download is missing: Start does what is left
)

// Status is what the settings show.
type Status struct {
	State     string `json:"state"`
	Percent   int    `json:"percent,omitempty"`
	Error     string `json:"error,omitempty"`
	Installed bool   `json:"installed"`
}

// Status returns the current step.
func (t *Tool) Status() Status {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.statusLocked()
}

func (t *Tool) statusLocked() Status {
	s := t.status
	s.Installed = t.installed()
	switch {
	case t.stop != nil:
	case !t.Enabled():
		s.State, s.Error = Off, ""
	case s.State != SignedOut && s.Installed:
		s.State = Ready
	default:
		s.State = SignedOut
	}
	return s
}

// On reports whether Gemini may get tasks. Whether it has a session is asked before each one.
func (t *Tool) On() bool { return t.Status().State == Ready }

func (t *Tool) set(s Status) {
	t.mu.Lock()
	t.status = s
	t.mu.Unlock()
	t.changed()
}

func (t *Tool) changed() {
	if t.OnChange != nil {
		t.OnChange()
	}
}

// Start turns Gemini on: it downloads the program and signs in, when they are missing. It returns
// at once; Status tells how it goes.
func (t *Tool) Start() error {
	t.mu.Lock()
	if t.stop != nil {
		t.mu.Unlock()
		return UserError("ya se está preparando")
	}
	if err := t.Enable(true); err != nil {
		t.mu.Unlock()
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	t.stop, t.status = cancel, Status{State: SigningIn}
	t.wg.Add(1)
	t.mu.Unlock()
	t.changed()
	go func() {
		defer t.wg.Done()
		defer cancel()
		err := t.prepare(ctx)
		s := Status{State: Ready}
		if err != nil {
			s = Status{State: SignedOut, Error: err.Error()}
			if ctx.Err() == context.Canceled {
				s.Error = "" // the user stopped it
			}
		}
		t.mu.Lock()
		t.stop, t.status = nil, s
		t.mu.Unlock()
		t.changed()
	}()
	return nil
}

func (t *Tool) prepare(ctx context.Context) error {
	if t.verify(ctx) != nil {
		t.set(Status{State: Downloading})
		if err := t.install(ctx, func(n int) { t.set(Status{State: Downloading, Percent: n}) }); err != nil {
			return err
		}
		t.set(Status{State: SigningIn})
	}
	if _, err := t.Login(ctx); err == nil {
		return nil
	}
	if err := t.signIn(ctx); err != nil {
		return err
	}
	_, err := t.Login(ctx)
	return err
}

// Cancel stops the download or the sign-in and waits for it.
func (t *Tool) Cancel() {
	t.mu.Lock()
	if t.stop != nil {
		t.stop()
	}
	t.mu.Unlock()
	t.wg.Wait()
}

// TurnOff keeps the program and its session, but it gets no more tasks.
func (t *Tool) TurnOff() error {
	t.Cancel()
	err := t.Enable(false)
	t.changed()
	return err
}

// LeftoverError means that the session is closed but some files could not be deleted.
type LeftoverError struct{ Err error }

func (e *LeftoverError) Error() string { return e.Err.Error() }
func (e *LeftoverError) Unwrap() error { return e.Err }

// Remove signs out and deletes everything the program left. If only the files are left, the error
// is a LeftoverError.
func (t *Tool) Remove(ctx context.Context) error {
	if err := t.TurnOff(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	if t.installed() { // the session is not in the folder: Windows keeps it
		if cmd, err := t.command(ctx, "logout"); err != nil {
			return err
		} else if err := cmd.Run(); err != nil {
			if _, err := t.Login(ctx); !errors.Is(err, errSigned) {
				return UserError("no se pudo cerrar la sesión de Google: no se borró nada")
			}
		}
	}
	err := os.RemoveAll(t.Dir)
	t.set(Status{})
	if err != nil {
		return &LeftoverError{err}
	}
	return nil
}
