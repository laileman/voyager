package socket

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"voyager/pkg/config"
	"voyager/pkg/vm"
)

type SSHTarget struct {
	IP      string
	User    string
	Port    int
	KeyPath string
}

func (t SSHTarget) baseArgs() []string {
	return []string{
		"-i", t.KeyPath,
		"-o", "StrictHostKeyChecking=no",
		"-o", "UserKnownHostsFile=/dev/null",
		"-o", "IdentitiesOnly=yes",
		"-o", "LogLevel=ERROR",
		"-p", fmt.Sprint(t.Port),
		fmt.Sprintf("%s@%s", t.User, t.IP),
	}
}

type Forward struct {
	VM     string    `json:"vm"`
	Name   string    `json:"name"`
	Remote string    `json:"remote"`
	Local  string    `json:"local"`
	PID    int       `json:"pid"`
	Since  time.Time `json:"since"`
}

func (f *Forward) Alive() bool {
	if f.PID <= 0 {
		return false
	}
	p, err := os.FindProcess(f.PID)
	if err != nil {
		return false
	}
	return p.Signal(syscall.Signal(0)) == nil
}

func (f *Forward) URL() string { return "unix://" + f.Local }

func SocketsDir() string { return filepath.Join(config.BaseDir(), "sockets") }

func DefaultName(remote string) string {
	base := filepath.Base(remote)
	base = strings.TrimSuffix(base, ".sock")
	if base == "" || base == "." || base == string(filepath.Separator) {
		return "sock"
	}
	return base
}

func DefaultLocal(vmName, name string) string {
	return filepath.Join(SocketsDir(), vmName, name+".sock")
}

func storePath(vmName string) string { return filepath.Join(vm.Dir(vmName), "forwards.json") }

func logPath(vmName, name string) string {
	return filepath.Join(vm.Dir(vmName), "forwards", name+".log")
}

func load(vmName string) ([]Forward, error) {
	data, err := os.ReadFile(storePath(vmName))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var fwds []Forward
	if err := json.Unmarshal(data, &fwds); err != nil {
		return nil, err
	}
	return fwds, nil
}

func save(vmName string, fwds []Forward) error {
	if err := os.MkdirAll(vm.Dir(vmName), 0755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(fwds, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(storePath(vmName), data, 0644)
}

// List returns the forwards for a VM, or every forward when vmName is empty.
func List(vmName string) ([]Forward, error) {
	if vmName != "" {
		return load(vmName)
	}
	entries, err := os.ReadDir(vm.VMsDir())
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var all []Forward
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		fwds, err := load(e.Name())
		if err != nil {
			continue
		}
		all = append(all, fwds...)
	}
	return all, nil
}

// Get finds a single forward by VM and name.
func Get(vmName, name string) (*Forward, error) {
	fwds, err := load(vmName)
	if err != nil {
		return nil, err
	}
	for i := range fwds {
		if fwds[i].Name == name {
			return &fwds[i], nil
		}
	}
	return nil, fmt.Errorf("no socket %q is forwarded for vm %s", name, vmName)
}

// RemoteExists checks that the socket is present inside the guest.
func RemoteExists(t SSHTarget, remote string) error {
	args := append(t.baseArgs(), fmt.Sprintf("test -S %s", remote))
	cmd := exec.Command("ssh", args...)
	_, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("waiting for socket %s ready", remote)
	}
	return nil
}

// Add creates (or replaces) a forward and waits until the local socket is live.
func Add(vmName string, t SSHTarget, name, remote, local string) (*Forward, error) {
	if strings.TrimSpace(remote) == "" {
		return nil, fmt.Errorf("remote socket path is required")
	}
	if name == "" {
		name = DefaultName(remote)
	}
	if local == "" {
		local = DefaultLocal(vmName, name)
	}
	abs, err := filepath.Abs(local)
	if err != nil {
		return nil, err
	}
	local = abs

	// Replace an existing forward with the same name.
	if _, err := Get(vmName, name); err == nil {
		if err := Remove(vmName, name); err != nil {
			return nil, err
		}
	}
	if err := os.MkdirAll(filepath.Dir(local), 0755); err != nil {
		return nil, err
	}
	_ = os.Remove(local)
	if err := os.MkdirAll(filepath.Dir(logPath(vmName, name)), 0755); err != nil {
		return nil, err
	}
	logFile, err := os.OpenFile(logPath(vmName, name), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return nil, err
	}
	defer logFile.Close()

	args := append(t.baseArgs(),
		"-N",
		"-o", "ExitOnForwardFailure=yes",
		"-o", "StreamLocalBindUnlink=yes",
		"-o", "ServerAliveInterval=15",
		"-o", "ServerAliveCountMax=3",
		"-L", fmt.Sprintf("%s:%s", local, remote),
	)
	cmd := exec.Command("ssh", args...)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}

	f := Forward{VM: vmName, Name: name, Remote: remote, Local: local, PID: cmd.Process.Pid, Since: time.Now()}
	if err := waitForSocket(local, 15*time.Second); err != nil {
		_ = syscall.Kill(cmd.Process.Pid, syscall.SIGKILL)
		return nil, fmt.Errorf("%w (see %s)", err, logPath(vmName, name))
	}

	fwds, _ := load(vmName)
	fwds = append(fwds, f)
	if err := save(vmName, fwds); err != nil {
		return nil, err
	}
	return &f, nil
}

// Update re-points an existing forward (new remote/local) and restarts it.
func Update(vmName, name string, t SSHTarget, remote, local string) (*Forward, error) {
	cur, err := Get(vmName, name)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(remote) == "" {
		remote = cur.Remote
	}
	if local == "" {
		local = cur.Local
	}
	return Add(vmName, t, name, remote, local)
}

// Remove stops a forward and deletes its host socket.
func Remove(vmName, name string) error {
	fwds, err := load(vmName)
	if err != nil {
		return err
	}
	var kept []Forward
	found := false
	for _, f := range fwds {
		if f.Name == name {
			found = true
			kill(f)
			_ = os.Remove(f.Local)
			continue
		}
		kept = append(kept, f)
	}
	if !found {
		return fmt.Errorf("no socket %q is forwarded for vm %s", name, vmName)
	}
	if len(kept) == 0 {
		return os.Remove(storePath(vmName))
	}
	return save(vmName, kept)
}

// Status returns a forward refreshed against the live process.
func Status(vmName, name string) (*Forward, error) {
	f, err := Get(vmName, name)
	if err != nil {
		return nil, err
	}
	if !f.Alive() {
		return nil, fmt.Errorf("socket %q for vm %s is stale (pid %d is gone); re-add with 'voyager socket add %s'",
			name, vmName, f.PID, vmName)
	}
	return f, nil
}

// Reap stops every active forward process for a VM (used when the VM stops)
// while keeping the forward definitions in forwards.json so they can be
// restored on `voyager start`.
func Reap(vmName string) {
	fwds, err := load(vmName)
	if err != nil {
		return
	}
	for i := range fwds {
		kill(fwds[i])
		_ = os.Remove(fwds[i].Local)
		fwds[i].PID = 0
	}
	if len(fwds) > 0 {
		_ = save(vmName, fwds)
	}
}

// Destroy stops every forward for a VM and removes the persisted forwards file
// (used when the VM is deleted).
func Destroy(vmName string) {
	fwds, err := load(vmName)
	if err != nil {
		return
	}
	for _, f := range fwds {
		kill(f)
		_ = os.Remove(f.Local)
	}
	_ = os.Remove(storePath(vmName))
}

func kill(f Forward) {
	if !f.Alive() {
		return
	}
	_ = syscall.Kill(f.PID, syscall.SIGTERM)
	for i := 0; i < 30 && f.Alive(); i++ {
		time.Sleep(100 * time.Millisecond)
	}
	if f.Alive() {
		_ = syscall.Kill(f.PID, syscall.SIGKILL)
	}
}

func waitForSocket(local string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("unix", local, time.Second)
		if err == nil {
			_ = conn.Close()
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return nil
}
