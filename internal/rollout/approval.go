package rollout

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"raah-daro/internal/tunnels"
)

// The installer holds its existing lock and a verified binary in a private
// directory. Neither the panel nor this protocol supplies paths or commands.
type Operation struct {
	ID      string    `json:"id"`
	Action  string    `json:"action"`
	Target  string    `json:"target"`
	SHA     string    `json:"sha256"`
	State   string    `json:"state"`
	Expires time.Time `json:"expires"`
}

var versionPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.+_-]{0,79}$`)
var ErrExpired = errors.New("approval no longer available")

func runtimeFile(socket, name string) string {
	if socket == "" {
		socket = ControlSocket
	}
	return filepath.Join(filepath.Dir(socket), name)
}

func record(socket string, op Operation) error {
	b, e := json.Marshal(op)
	if e != nil {
		return e
	}
	return tunnels.ReplaceFile(runtimeFile(socket, "operation.json"), b)
}

func CurrentOperation(socket string) *Operation {
	path := runtimeFile(socket, "operation.json")
	fi, e := os.Lstat(path)
	if e != nil || !fi.Mode().IsRegular() || fi.Size() > 2048 {
		return nil
	}
	var op Operation
	raw, e := os.ReadFile(path)
	if e != nil || json.Unmarshal(raw, &op) != nil {
		return nil
	}
	if len(op.ID) != 32 || len(op.SHA) != 64 || !versionPattern.MatchString(op.Target) || (op.Action != "update" && op.Action != "rollback") || op.Expires.IsZero() {
		return nil
	}
	if _, err := hex.DecodeString(op.ID + op.SHA); err != nil {
		return nil
	}
	switch op.State {
	case "waiting", "applying", "expired", "completed", "cancelled", "restored", "failed":
	default:
		return nil
	}
	if (op.State == "waiting" || op.State == "applying") && !time.Now().Before(op.Expires) {
		op.State = "expired"
	}
	return &op
}

func AwaitApproval(ctx context.Context, socket, action, target, digest string) error {
	if (action != "update" && action != "rollback") || !versionPattern.MatchString(target) || len(digest) != 64 {
		return errors.New("invalid deployment metadata")
	}
	if _, e := hex.DecodeString(digest); e != nil {
		return e
	}
	var id [16]byte
	if _, e := rand.Read(id[:]); e != nil {
		return e
	}
	path := runtimeFile(socket, "approve.sock")
	if fi, e := os.Lstat(path); e == nil && fi.Mode()&os.ModeSocket != 0 {
		// Calls from install.sh are serialized by flock. Recover after interruption.
		if e = os.Remove(path); e != nil {
			return e
		}
	}
	l, e := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if e != nil {
		return e
	}
	defer l.Close()
	stop := context.AfterFunc(ctx, func() { _ = l.Close() })
	defer stop()
	op := Operation{hex.EncodeToString(id[:]), action, target, digest, "waiting", time.Now().UTC().Add(2 * time.Minute)}
	if e = record(socket, op); e != nil {
		return e
	}
	_ = l.SetDeadline(op.Expires)
	for {
		conn, err := l.Accept()
		if err != nil {
			op.State = "expired"
			_ = record(socket, op)
			return ErrExpired
		}
		_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
		var msg [33]byte
		_, err = io.ReadFull(conn, msg[:])
		if err != nil || string(msg[1:]) != op.ID || (msg[0] != 'Y' && msg[0] != 'N') || !time.Now().Before(op.Expires) || ctx.Err() != nil {
			_ = conn.Close()
			continue
		}
		op.State = "cancelled"
		if msg[0] == 'Y' {
			op.State = "applying"
			op.Expires = time.Now().UTC().Add(time.Minute)
		}
		err = record(socket, op)
		if err == nil {
			_, err = conn.Write([]byte("ok"))
		}
		_ = conn.Close()
		if err != nil {
			return err
		}
		if msg[0] == 'N' {
			return errors.New("cancelled by operator")
		}
		return nil
	}
}

func Decide(ctx context.Context, socket, id string, accept bool) error {
	if len(id) != 32 {
		return ErrExpired
	}
	d := net.Dialer{Timeout: 2 * time.Second}
	c, e := d.DialContext(ctx, "unix", runtimeFile(socket, "approve.sock"))
	if e != nil {
		return ErrExpired
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(2 * time.Second))
	choice := "N"
	if accept {
		choice = "Y"
	}
	if _, e = io.WriteString(c, choice+id); e != nil {
		return e
	}
	var reply [2]byte
	if _, e = io.ReadFull(c, reply[:]); e != nil || string(reply[:]) != "ok" {
		return ErrExpired
	}
	return nil
}

func FinishOperation(socket, state string) error {
	op := CurrentOperation(socket)
	if op == nil || op.State != "applying" || (state != "completed" && state != "restored" && state != "failed") {
		return fmt.Errorf("no matching install operation")
	}
	op.State = state
	return record(socket, *op)
}
