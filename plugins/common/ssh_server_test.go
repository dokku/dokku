package common

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// hangingSshServer is an in-process ssh server whose exec requests never
// finish unless handleExec is set, recording the signals sent to them
type hangingSshServer struct {
	addr       *net.TCPAddr
	started    chan struct{}
	signals    chan string
	handleExec func(channel ssh.Channel)
}

// startHangingSshServer starts a hangingSshServer accepting any public key
func startHangingSshServer(t *testing.T) *hangingSshServer {
	t.Helper()
	return startSshServer(t, nil)
}

// startSshServer starts a hangingSshServer accepting any public key, calling
// handleExec with the channel of each exec request when it is set
func startSshServer(t *testing.T, handleExec func(channel ssh.Channel)) *hangingSshServer {
	t.Helper()
	_, hostKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate host key: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(hostKey)
	if err != nil {
		t.Fatalf("host key signer: %v", err)
	}
	config := &ssh.ServerConfig{
		PublicKeyCallback: func(ssh.ConnMetadata, ssh.PublicKey) (*ssh.Permissions, error) {
			return nil, nil
		},
	}
	config.AddHostKey(signer)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { listener.Close() })

	server := &hangingSshServer{
		addr:       listener.Addr().(*net.TCPAddr),
		started:    make(chan struct{}, 1),
		signals:    make(chan string, 4),
		handleExec: handleExec,
	}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go server.serve(conn, config)
		}
	}()
	return server
}

// serve handles one ssh connection, never replying with an exit status
func (s *hangingSshServer) serve(conn net.Conn, config *ssh.ServerConfig) {
	defer conn.Close()
	_, channels, requests, err := ssh.NewServerConn(conn, config)
	if err != nil {
		return
	}
	go ssh.DiscardRequests(requests)
	for newChannel := range channels {
		channel, channelRequests, err := newChannel.Accept()
		if err != nil {
			continue
		}
		go func() {
			defer channel.Close()
			for request := range channelRequests {
				switch request.Type {
				case "exec":
					request.Reply(true, nil)
					s.started <- struct{}{}
					if s.handleExec != nil {
						go s.handleExec(channel)
					}
				case "signal":
					var payload struct{ Signal string }
					_ = ssh.Unmarshal(request.Payload, &payload)
					s.signals <- payload.Signal
					request.Reply(true, nil)
				default:
					request.Reply(true, nil)
				}
			}
		}()
	}
}

// writeTestSshKey writes a client key and empty known_hosts files under dir,
// and pins DOKKU_SYSTEM_USER/GROUP to the running test user so the chown of
// known_hosts in SshTask.Execute works on hosts without a dokku user
func writeTestSshKey(t *testing.T, dir string) string {
	t.Helper()
	current, err := user.Current()
	if err != nil {
		t.Fatalf("current user: %v", err)
	}
	group, err := user.LookupGroupId(current.Gid)
	if err != nil {
		t.Fatalf("current group: %v", err)
	}
	t.Setenv("DOKKU_SYSTEM_USER", current.Username)
	t.Setenv("DOKKU_SYSTEM_GROUP", group.Name)

	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate client key: %v", err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatalf("marshal client key: %v", err)
	}
	sshDir := filepath.Join(dir, ".ssh")
	if err := os.MkdirAll(sshDir, 0700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	keyPath := filepath.Join(sshDir, "id_ed25519")
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0600); err != nil {
		t.Fatalf("write client key: %v", err)
	}
	if err := os.WriteFile(filepath.Join(sshDir, "known_hosts"), []byte{}, 0600); err != nil {
		t.Fatalf("write known_hosts: %v", err)
	}
	return keyPath
}

func TestSshTaskExecuteStopsOnCancel(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("DOKKU_ROOT", dir)
	keyPath := writeTestSshKey(t, dir)
	server := startHangingSshServer(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	type outcome struct {
		result SshResult
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		result, err := SshTask{
			AllowUknownHosts:   true,
			Command:            "sleep",
			Args:               []string{"infinity"},
			DisableStdioBuffer: true,
			Hostname:           server.addr.IP.String(),
			Port:               uint(server.addr.Port),
			SshKeyPath:         keyPath,
			Username:           "dokku",
		}.Execute(ctx)
		done <- outcome{result, err}
	}()

	select {
	case <-server.started:
	case <-time.After(10 * time.Second):
		t.Fatal("the remote command was not started")
	}
	cancel()

	select {
	case got := <-done:
		if got.err != context.Canceled || !got.result.Cancelled {
			t.Errorf("Execute() = %+v, %v, want a cancelled result", got.result, got.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Execute did not return after its context was cancelled")
	}

	select {
	case signal := <-server.signals:
		if signal != string(ssh.SIGINT) {
			t.Errorf("signal = %q, want %q", signal, ssh.SIGINT)
		}
	case <-time.After(time.Second):
		t.Error("the remote command was not sent SIGINT")
	}
}

func TestCallSshCommandWithContextStopsSignalHandling(t *testing.T) {
	before := runtime.NumGoroutine()
	for i := 0; i < 50; i++ {
		_, _ = CallSshCommandWithContext(context.Background(), SshCommandInput{
			Command:    "true",
			RemoteHost: "invalid-" + strconv.Itoa(i),
		})
	}

	deadline := time.Now().Add(2 * time.Second)
	for runtime.NumGoroutine()-before >= 10 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if leaked := runtime.NumGoroutine() - before; leaked >= 10 {
		t.Errorf("%d goroutines are left waiting for a signal after the calls returned", leaked)
	}
}
