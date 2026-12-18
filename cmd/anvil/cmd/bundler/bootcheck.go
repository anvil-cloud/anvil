package bundler

import (
	"bytes"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Boot check for WebFunction (contributing/design/web-function/design.md, D8).
//
// Lambda doesn't health-check a revision before routing to it: a server that
// crashes on startup takes all traffic and every request gets a 502. So the
// CLI starts the built server locally first and fails the deploy, before
// anything is uploaded, if it doesn't listen within Lambda's own startup
// limit.

// BootTimeout is Lambda's startup limit for a Web Function.
const BootTimeout = 10 * time.Second

// stderrTailLines is how much of the server's output a failure shows.
const stderrTailLines = 20

// BootCheckResult is the outcome of BootCheck.
type BootCheckResult struct {
	// Skipped is non-empty when the check couldn't run (no node on PATH).
	Skipped string
	// Warning is non-empty for a non-fatal concern (local Node isn't 24).
	Warning string
}

// BootCheck runs `node index.js` in dir with AWS_LAMBDA_HTTP_ENDPOINT set to
// a free local port and waits until something accepts a TCP connection
// there. Any HTTP status counts; apps have no common health route. The
// user's shell environment is passed through (minus PORT, which Lambda
// doesn't set), but not the component's environment values.
func BootCheck(dir string, timeout time.Duration) (*BootCheckResult, error) {
	node, err := exec.LookPath("node")
	if err != nil {
		return &BootCheckResult{Skipped: "node isn't on PATH, so the server couldn't be started locally"}, nil
	}

	res := &BootCheckResult{}
	if major := nodeMajor(node); major != 0 && major != 24 {
		res.Warning = fmt.Sprintf("local Node is v%d; Web Functions run Node 24, so the boot check may differ from Lambda", major)
	}

	port, err := freePort()
	if err != nil {
		return nil, fmt.Errorf("boot check: finding a free port: %w", err)
	}
	addr := "127.0.0.1:" + strconv.Itoa(port)

	cmd := exec.Command(node, "index.js")
	cmd.Dir = dir
	cmd.Env = append(withoutEnv(os.Environ(), "PORT", "AWS_LAMBDA_HTTP_ENDPOINT"),
		"AWS_LAMBDA_HTTP_ENDPOINT="+addr,
		"NODE_ENV=production",
	)
	out := &tailBuffer{max: 64 << 10}
	cmd.Stdout = out
	cmd.Stderr = out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("boot check: starting node: %w", err)
	}

	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	defer stop(cmd, exited)

	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		select {
		case err := <-exited:
			exited <- err // let stop see it
			return nil, fmt.Errorf("the server exited before it listened (%v). Last output:\n%s", exitStatus(err), out.tail(stderrTailLines))
		default:
		}
		if conn, err := net.DialTimeout("tcp", addr, 200*time.Millisecond); err == nil {
			conn.Close()
			return res, nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return nil, fmt.Errorf("the server didn't listen on AWS_LAMBDA_HTTP_ENDPOINT (%s) within %s. "+
		"Read the port from PORT (set by the prelude) or from AWS_LAMBDA_HTTP_ENDPOINT. Last output:\n%s",
		addr, timeout, out.tail(stderrTailLines))
}

// stop sends SIGTERM to the server's process group, then SIGKILL after 1 s
// (Lambda's own shutdown grace).
func stop(cmd *exec.Cmd, exited chan error) {
	pgid := -cmd.Process.Pid
	_ = syscall.Kill(pgid, syscall.SIGTERM)
	select {
	case <-exited:
	case <-time.After(time.Second):
		_ = syscall.Kill(pgid, syscall.SIGKILL)
		<-exited
	}
}

func exitStatus(err error) string {
	if err == nil {
		return "exit code 0"
	}
	return err.Error()
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

func nodeMajor(node string) int {
	out, err := exec.Command(node, "--version").Output()
	if err != nil {
		return 0
	}
	v := strings.TrimPrefix(strings.TrimSpace(string(out)), "v")
	major, _ := strconv.Atoi(strings.SplitN(v, ".", 2)[0])
	return major
}

func withoutEnv(env []string, names ...string) []string {
	out := env[:0:0]
	for _, kv := range env {
		drop := false
		for _, n := range names {
			if strings.HasPrefix(kv, n+"=") {
				drop = true
				break
			}
		}
		if !drop {
			out = append(out, kv)
		}
	}
	return out
}

// tailBuffer keeps the last max bytes written to it.
type tailBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
	max int
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf.Write(p)
	if over := t.buf.Len() - t.max; over > 0 {
		t.buf.Next(over)
	}
	return len(p), nil
}

func (t *tailBuffer) tail(n int) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	lines := strings.Split(strings.TrimRight(t.buf.String(), "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	s := strings.Join(lines, "\n")
	if strings.TrimSpace(s) == "" {
		return "  (no output)"
	}
	return "  " + strings.ReplaceAll(s, "\n", "\n  ")
}
