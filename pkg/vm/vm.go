package vm

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/Code-Hex/vz/v3"

	"voyager/pkg/cloudinit"
	"voyager/pkg/config"
	"voyager/pkg/image"
	"voyager/pkg/kernel"
	"voyager/pkg/network"
)

type State struct {
	Name                 string          `json:"name"`
	Config               config.VMConfig `json:"config"`
	Status               string          `json:"status"`
	PID                  int             `json:"pid"`
	MAC                  string          `json:"mac"`
	IP                   string          `json:"ip"`
	DiskPath             string          `json:"disk_path"`
	KernelPath           string          `json:"kernel_path,omitempty"`
	InitrdPath           string          `json:"initrd_path,omitempty"`
	KernelCmdline        string          `json:"kernel_cmdline,omitempty"`
	CreatedAt            time.Time       `json:"created_at"`
	NetworkName          string          `json:"network_name"`
	NetworkInterfaceName string          `json:"network_interface_name"`
}

func VMsDir() string {
	return filepath.Join(config.BaseDir(), "vms")
}

func Dir(name string) string {
	return filepath.Join(VMsDir(), name)
}

func StatePath(name string) string {
	return filepath.Join(Dir(name), "state.json")
}

func SaveState(st *State) error {
	if err := os.MkdirAll(Dir(st.Name), 0755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(StatePath(st.Name), data, 0644)
}

func LoadState(name string) (*State, error) {
	data, err := os.ReadFile(StatePath(name))
	if err != nil {
		return nil, newVMNotFoundError(name)
	}
	var st State
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, err
	}
	st.RefreshStatus()
	return &st, nil
}

func newVMNotFoundError(name string) error {
	return fmt.Errorf("VM %s not found", name)
}

func (s *State) RefreshStatus() {
	if s.PID > 0 && isProcessAlive(s.PID) {
		s.Status = "Running"
		if s.IP == "" {
			subnet := ""
			if netDef, err := network.FromConfig(s.Config.Network); err == nil {
				subnet = netDef.Subnet
			}
			if ip, err := network.DiscoverIP(s.MAC, subnet); err == nil {
				s.IP = ip
				_ = SaveState(s)
			}
		}
	} else if s.Status == "Running" {
		s.Status = "Stopped"
		s.PID = 0
	}
}

func List() ([]*State, error) {
	entries, err := os.ReadDir(VMsDir())
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var states []*State
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		st, err := LoadState(e.Name())
		if err != nil {
			continue
		}
		states = append(states, st)
	}
	return states, nil
}

func Delete(name string) error {
	_ = Stop(name)
	return os.RemoveAll(Dir(name))
}

func isProcessAlive(pid int) bool {
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	return p.Signal(syscall.Signal(0)) == nil
}

func checkStaticIPConflict(cfg *config.VMConfig, ip string) error {
	if states, err := List(); err == nil {
		for _, s := range states {
			if s.Name == cfg.Name {
				continue
			}
			if s.IP == ip || s.Config.Network.IP == ip {
				return fmt.Errorf("static IP %s is already claimed by vm %s", ip, s.Name)
			}
		}
	}
	if st, err := LoadState(cfg.Name); err == nil && st.IP == ip {
		return nil
	}
	if network.IsIPInUse(ip) {
		return fmt.Errorf("static IP %s is already in use on the %s layer-2 segment", ip, cfg.Network.Name)
	}
	return nil
}

// ensureNetwork validates that the referenced network exists in `voyager net`
// (the built-in `default` network is auto-initialized).
func ensureNetwork(cfg *config.VMConfig, _ image.Progress) (network.Network, error) {
	return network.FromConfig(cfg.Network)
}

func GenerateMAC() string {
	buf := make([]byte, 3)
	_, _ = rand.Read(buf)
	return fmt.Sprintf("52:54:00:%02x:%02x:%02x", buf[0], buf[1], buf[2])
}

func Prepare(cfg *config.VMConfig, prog image.Progress) (*State, error) {
	vmDir := Dir(cfg.Name)
	if err := os.MkdirAll(vmDir, 0755); err != nil {
		return nil, err
	}

	netDef, err := ensureNetwork(cfg, prog)
	if err != nil {
		return nil, err
	}

	if existing, err := LoadState(cfg.Name); err == nil {
		if existing.Status == "Running" {
			existing.Config.Network = cfg.Network
			if err := SaveState(existing); err != nil {
				return nil, err
			}
			return existing, nil
		}
	}

	baseRaw, err := image.EnsureBaseRawImage(cfg.Image, prog)
	if err != nil {
		return nil, err
	}

	if ip := strings.TrimSpace(cfg.Network.IP); ip != "" && !strings.EqualFold(ip, "dhcp") {
		if err := checkStaticIPConflict(cfg, ip); err != nil {
			return nil, err
		}
	}

	diskBytes, err := config.ParseBytes(cfg.Disk)
	if err != nil {
		return nil, err
	}
	diskPath := filepath.Join(vmDir, "root.raw")
	if _, err := os.Stat(diskPath); os.IsNotExist(err) {
		if prog != nil {
			prog("creating disk ("+cfg.Disk+")", -1, -1)
		}
		if err := image.CloneAndResizeDisk(baseRaw, diskPath, diskBytes); err != nil {
			return nil, err
		}
	}

	for _, d := range cfg.Disks {
		if d.Name == "" {
			continue
		}
		extraPath := filepath.Join(vmDir, d.Name+".raw")
		if _, err := os.Stat(extraPath); os.IsNotExist(err) {
			size, err := config.ParseBytes(d.Size)
			if err != nil {
				return nil, err
			}
			if prog != nil {
				prog(fmt.Sprintf("creating disk %s (%s)", d.Name, d.Size), -1, -1)
			}
			if err := image.CreateEmptyDisk(extraPath, int64(size)); err != nil {
				return nil, err
			}
		}
	}

	if prog != nil {
		prog("building cloud-init ISO", -1, -1)
	}
	if _, err := cloudinit.BuildSeedISO(cfg, netDef.Gateway, vmDir); err != nil {
		return nil, err
	}

	var kernelPath, initrdPath, kernelCmdline string
	if !cfg.Kernel.IsEmpty() {
		// Note: Apple Virtualization.framework (VZLinuxBootLoader) on Apple Silicon
		// always boots an arm64 Linux kernel (even when arch: amd64 is configured for
		// Rosetta 2 userland), unless an explicit kernel.arch or /amd64 suffix is requested.
		kArch := "arm64"
		if cfg.Kernel.Arch != "" {
			kArch = config.NormalizeArch(cfg.Kernel.Arch)
		}
		lp, err := kernel.Pull(cfg.Kernel.Ref(), cfg.Kernel.Initrd, prog, kArch)
		if err != nil {
			return nil, fmt.Errorf("prepare custom kernel: %w", err)
		}
		if detected := kernel.DetectKernelFileArch(lp.KernelPath); detected == "amd64" {
			return nil, fmt.Errorf("kernel %q is an amd64 (x86_64) kernel image; Apple Virtualization.framework requires an arm64 kernel to boot (for arch: amd64 VMs, use an arm64 kernel + Rosetta 2)", lp.KernelPath)
		}
		kernelPath = lp.KernelPath
		initrdPath = lp.InitrdPath
		kernelCmdline = cfg.Kernel.Cmdline
		if kernelCmdline == "" {
			kernelCmdline = lp.Cmdline
		}
		if kernelCmdline == "" {
			kernelCmdline = kernel.DefaultCmdline
		}
	}

	mac := GenerateMAC()
	if old, err := LoadState(cfg.Name); err == nil && old.MAC != "" {
		mac = old.MAC
	}

	st := &State{
		Name:          cfg.Name,
		Config:        *cfg,
		Status:        "Stopped",
		MAC:           mac,
		DiskPath:      diskPath,
		KernelPath:    kernelPath,
		InitrdPath:    initrdPath,
		KernelCmdline: kernelCmdline,
		CreatedAt:     time.Now(),
		NetworkName:   netDef.Name,
	}
	if err := SaveState(st); err != nil {
		return nil, err
	}
	return st, nil
}

// SupervisorPath locates the codesigned voyager-vz helper that runs the VM.
// It is staged into ~/.voyager/bin/voyager-vz when needed so macOS system daemons
// or LaunchServices paths do not block execution.
func SupervisorPath() (string, error) {
	if p := os.Getenv("VOYAGER_VZ"); p != "" {
		return p, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	helper := filepath.Join(filepath.Dir(exe), "voyager-vz")
	info, err := os.Stat(helper)
	if err != nil {
		return "", fmt.Errorf("virtualization helper %q not found; build it with 'make build'", helper)
	}
	stagedDir := filepath.Join(config.BaseDir(), "bin")
	staged := filepath.Join(stagedDir, "voyager-vz")
	if stagedInfo, err := os.Stat(staged); err != nil || stagedInfo.ModTime().Before(info.ModTime()) {
		if err := os.MkdirAll(stagedDir, 0755); err == nil {
			if data, err := os.ReadFile(helper); err == nil {
				tmp := staged + ".tmp"
				if err := os.WriteFile(tmp, data, 0755); err == nil {
					if ent, err := exec.Command("codesign", "-d", "--entitlements", ":-", helper).Output(); err == nil && len(ent) > 0 {
						entFile := tmp + ".entitlements"
						if err := os.WriteFile(entFile, ent, 0600); err == nil {
							_ = exec.Command("codesign", "--entitlements", entFile, "--force", "-s", "-", tmp).Run()
							_ = os.Remove(entFile)
						}
					} else {
						_ = exec.Command("codesign", "--force", "-s", "-", tmp).Run()
					}
					_ = os.Rename(tmp, staged)
				}
			}
		}
	}
	if _, err := os.Stat(staged); err == nil {
		return staged, nil
	}
	return helper, nil
}

func StartDaemon(name string) (*State, error) {
	st, err := LoadState(name)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("VM %s not started or not found. Use 'voyager start %s' or 'voyager create -f examples/full.yaml'", name, name)
		}
		return nil, err
	}
	if st.Status == "Running" {
		return st, nil
	}

	helper, err := SupervisorPath()
	if err != nil {
		return nil, err
	}
	logFile, err := os.OpenFile(filepath.Join(Dir(name), "daemon.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return nil, err
	}
	defer logFile.Close()

	cmd := exec.Command(helper, name)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}

	st.PID = cmd.Process.Pid
	st.Status = "Running"
	_ = SaveState(st)
	return st, nil
}

func Stop(name string) error {
	st, err := LoadState(name)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("VM %s not found", name)
		}
		return err
	}
	if st.PID > 0 && isProcessAlive(st.PID) {
		_ = syscall.Kill(st.PID, syscall.SIGTERM)
		for i := 0; i < 30; i++ {
			if !isProcessAlive(st.PID) {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if isProcessAlive(st.PID) {
			_ = syscall.Kill(st.PID, syscall.SIGKILL)
		}
	}
	st.Status = "Stopped"
	st.PID = 0
	return SaveState(st)
}

func BuildVZConfig(st *State) (*vz.VirtualMachineConfiguration, *NetworkRuntime, error) {
	vmDir := Dir(st.Name)
	rt := &NetworkRuntime{}
	ok := false
	defer func() {
		if !ok {
			rt.Close()
		}
	}()

	memBytes, err := config.ParseBytes(st.Config.Memory)
	if err != nil {
		return nil, nil, err
	}

	var bootLoader vz.BootLoader
	if st.KernelPath != "" {
		cmdline := st.KernelCmdline
		if cmdline == "" {
			cmdline = kernel.DefaultCmdline
		}
		opts := []vz.LinuxBootLoaderOption{vz.WithCommandLine(cmdline)}
		if st.InitrdPath != "" {
			opts = append(opts, vz.WithInitrd(st.InitrdPath))
		}
		bootLoader, err = vz.NewLinuxBootLoader(st.KernelPath, opts...)
		if err != nil {
			return nil, nil, fmt.Errorf("create Linux bootloader (%s): %w", st.KernelPath, err)
		}
	} else {
		nvramPath := filepath.Join(vmDir, "efi_nvram.bin")
		var efiStore *vz.EFIVariableStore
		if _, err := os.Stat(nvramPath); os.IsNotExist(err) {
			efiStore, err = vz.NewEFIVariableStore(nvramPath, vz.WithCreatingEFIVariableStore())
			if err != nil {
				return nil, nil, fmt.Errorf("create EFI store: %w", err)
			}
		} else {
			efiStore, err = vz.NewEFIVariableStore(nvramPath)
			if err != nil {
				return nil, nil, fmt.Errorf("open EFI store: %w", err)
			}
		}
		bootLoader, err = vz.NewEFIBootLoader(vz.WithEFIVariableStore(efiStore))
		if err != nil {
			return nil, nil, fmt.Errorf("create EFI bootloader: %w", err)
		}
	}

	vzCfg, err := vz.NewVirtualMachineConfiguration(bootLoader, st.Config.CPUs, memBytes)
	if err != nil {
		return nil, nil, fmt.Errorf("new VM config: %w", err)
	}

	idPath := filepath.Join(vmDir, "machine_id.bin")
	var machineID *vz.GenericMachineIdentifier
	if data, err := os.ReadFile(idPath); err == nil {
		machineID, err = vz.NewGenericMachineIdentifierWithData(data)
		if err != nil {
			machineID, _ = vz.NewGenericMachineIdentifier()
		}
	} else {
		machineID, err = vz.NewGenericMachineIdentifier()
		if err != nil {
			return nil, nil, err
		}
		_ = os.WriteFile(idPath, machineID.DataRepresentation(), 0644)
	}
	platformCfg, err := vz.NewGenericPlatformConfiguration(vz.WithGenericMachineIdentifier(machineID))
	if err != nil {
		return nil, nil, err
	}
	vzCfg.SetPlatformVirtualMachineConfiguration(platformCfg)

	consoleFile, err := os.OpenFile(filepath.Join(vmDir, "console.log"), os.O_CREATE|os.O_RDWR|os.O_APPEND, 0644)
	if err != nil {
		return nil, nil, err
	}
	devNull, err := os.OpenFile(os.DevNull, os.O_RDONLY, 0)
	if err != nil {
		return nil, nil, err
	}
	serialAttachment, err := vz.NewFileHandleSerialPortAttachment(devNull, consoleFile)
	if err != nil {
		return nil, nil, err
	}
	serialCfg, err := vz.NewVirtioConsoleDeviceSerialPortConfiguration(serialAttachment)
	if err != nil {
		return nil, nil, err
	}
	vzCfg.SetSerialPortsVirtualMachineConfiguration([]*vz.VirtioConsoleDeviceSerialPortConfiguration{serialCfg})

	// Storage Devices: root.raw + seed.iso
	var storageDevices []vz.StorageDeviceConfiguration
	rootAttachment, err := vz.NewDiskImageStorageDeviceAttachmentWithCacheAndSync(
		st.DiskPath,
		false,
		vz.DiskImageCachingModeAutomatic,
		vz.DiskImageSynchronizationModeFsync,
	)
	if err != nil {
		return nil, nil, fmt.Errorf("attach root disk: %w", err)
	}
	rootDev, err := vz.NewVirtioBlockDeviceConfiguration(rootAttachment)
	if err != nil {
		return nil, nil, err
	}
	storageDevices = append(storageDevices, rootDev)

	seedPath := filepath.Join(vmDir, "seed.iso")
	if _, err := os.Stat(seedPath); err == nil {
		seedAttachment, err := vz.NewDiskImageStorageDeviceAttachment(seedPath, true)
		if err != nil {
			return nil, nil, fmt.Errorf("attach seed.iso: %w", err)
		}
		seedDev, err := vz.NewVirtioBlockDeviceConfiguration(seedAttachment)
		if err != nil {
			return nil, nil, err
		}
		storageDevices = append(storageDevices, seedDev)
	}

	// 额外的块存储磁盘：原样附加，不格式化、不挂载
	for _, d := range st.Config.Disks {
		extraPath := filepath.Join(vmDir, d.Name+".raw")
		attachment, err := vz.NewDiskImageStorageDeviceAttachmentWithCacheAndSync(
			extraPath,
			false,
			vz.DiskImageCachingModeAutomatic,
			vz.DiskImageSynchronizationModeFsync,
		)
		if err != nil {
			return nil, nil, fmt.Errorf("attach disk %s: %w", d.Name, err)
		}
		dev, err := vz.NewVirtioBlockDeviceConfiguration(attachment)
		if err != nil {
			return nil, nil, err
		}
		storageDevices = append(storageDevices, dev)
	}
	vzCfg.SetStorageDevicesVirtualMachineConfiguration(storageDevices)

	// Network: attach to the referenced network's dedicated L2 bridge/subnet.
	natAttachment, err := vz.NewNATNetworkDeviceAttachment()
	if err != nil {
		return nil, nil, fmt.Errorf("create vmnet attachment: %w", err)
	}
	netCfg, err := vz.NewVirtioNetworkDeviceConfiguration(natAttachment)
	if err != nil {
		return nil, nil, err
	}
	subnet := ""
	if nd, err := network.FromConfig(st.Config.Network); err == nil {
		subnet = nd.Subnet
	}
	if subnet != "" && subnet != "192.168.64.0/24" {
		if err := attachVmnetSubnet(netCfg, subnet, rt); err != nil {
			return nil, nil, err
		}
	}
	hwAddr, err := net.ParseMAC(st.MAC)
	if err != nil {
		return nil, nil, err
	}
	macAddr, err := vz.NewMACAddress(hwAddr)
	if err != nil {
		return nil, nil, err
	}
	netCfg.SetMACAddress(macAddr)
	vzCfg.SetNetworkDevicesVirtualMachineConfiguration([]*vz.VirtioNetworkDeviceConfiguration{netCfg})

	var fsConfigs []vz.DirectorySharingDeviceConfiguration
	if config.NormalizeArch(st.Config.Arch) == "amd64" {
		rosettaShare, err := vz.NewLinuxRosettaDirectoryShare()
		if err != nil {
			return nil, nil, fmt.Errorf("create Rosetta directory share for arch=amd64 (run 'softwareupdate --install-rosetta' if missing): %w", err)
		}
		rosettaFsCfg, err := vz.NewVirtioFileSystemDeviceConfiguration("rosetta")
		if err != nil {
			return nil, nil, err
		}
		rosettaFsCfg.SetDirectoryShare(rosettaShare)
		fsConfigs = append(fsConfigs, rosettaFsCfg)
	}
	for i, m := range st.Config.Mounts {
		hostPath := config.ExpandPath(m.Host)
		_ = os.MkdirAll(hostPath, 0755)
		dir, err := vz.NewSharedDirectory(hostPath, !m.Writable)
		if err != nil {
			return nil, nil, err
		}
		share, err := vz.NewSingleDirectoryShare(dir)
		if err != nil {
			return nil, nil, err
		}
		tag := fmt.Sprintf("mount%d", i)
		fsCfg, err := vz.NewVirtioFileSystemDeviceConfiguration(tag)
		if err != nil {
			return nil, nil, err
		}
		fsCfg.SetDirectoryShare(share)
		fsConfigs = append(fsConfigs, fsCfg)
	}
	if len(fsConfigs) > 0 {
		vzCfg.SetDirectorySharingDevicesVirtualMachineConfiguration(fsConfigs)
	}

	entropyCfg, err := vz.NewVirtioEntropyDeviceConfiguration()
	if err != nil {
		return nil, nil, err
	}
	vzCfg.SetEntropyDevicesVirtualMachineConfiguration([]*vz.VirtioEntropyDeviceConfiguration{entropyCfg})

	valid, err := vzCfg.Validate()
	if err != nil || !valid {
		return nil, nil, fmt.Errorf("VirtualMachineConfiguration validation failed: %w", err)
	}
	ok = true
	return vzCfg, rt, nil
}

func RunSupervisor(name string) error {
	st, err := LoadState(name)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("VM %s not started or not found. Use 'voyager start %s' or 'voyager create -f examples/full.yaml'", name, name)
		}
		return err
	}
	vzCfg, rt, err := BuildVZConfig(st)
	if err != nil {
		return err
	}
	defer rt.Close()
	machine, err := vz.NewVirtualMachine(vzCfg)
	if err != nil {
		return fmt.Errorf("new virtual machine: %w", err)
	}
	if err := machine.Start(); err != nil {
		return fmt.Errorf("start virtual machine: %w", err)
	}

	st.PID = os.Getpid()
	st.Status = "Running"
	_ = SaveState(st)

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	for {
		select {
		case newState := <-machine.StateChangedNotify():
			if newState == vz.VirtualMachineStateStopped || newState == vz.VirtualMachineStateError {
				st.Status = "Stopped"
				st.PID = 0
				_ = SaveState(st)
				return nil
			}
		case <-sigCh:
			if machine.CanRequestStop() {
				_, _ = machine.RequestStop()
			}
			_ = machine.Stop()
			st.Status = "Stopped"
			st.PID = 0
			_ = SaveState(st)
			return nil
		}
	}
}
