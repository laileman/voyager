package kernel

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"voyager/pkg/config"
	"voyager/pkg/image"
)

type Entry struct {
	Alias       string `json:"alias"`
	Version     string `json:"version"`
	Distro      string `json:"distro"`
	Arch        string `json:"arch"`
	KernelURL   string `json:"kernel_url"`
	InitrdURL   string `json:"initrd_url,omitempty"`
	Cmdline     string `json:"cmdline,omitempty"`
	Description string `json:"description"`
}

type LocalPaths struct {
	Alias      string `json:"alias"`
	Arch       string `json:"arch"`
	KernelPath string `json:"kernel_path"`
	InitrdPath string `json:"initrd_path,omitempty"`
	Cmdline    string `json:"cmdline,omitempty"`
}

const DefaultCmdline = "console=hvc0 root=/dev/vda1 rw"

// Registry lists public, directly usable ARM64 and AMD64 Linux kernels (and
// matching initrds containing Virtio block/net/fs drivers) indexed by
// "<alias>/<arch>" as well as bare "<alias>" (which resolves to the requested
// or native arch).
var Catalog = []Entry{
	// --- ARM64 Kernels ---
	{
		Alias:       "ubuntu:6.8",
		Version:     "6.8.0-generic",
		Distro:      "ubuntu-24.04",
		Arch:        "arm64",
		KernelURL:   "https://cloud-images.ubuntu.com/noble/current/unpacked/noble-server-cloudimg-arm64-vmlinuz-generic",
		InitrdURL:   "https://cloud-images.ubuntu.com/noble/current/unpacked/noble-server-cloudimg-arm64-initrd-generic",
		Cmdline:     DefaultCmdline,
		Description: "Ubuntu 24.04 LTS (Noble) Generic ARM64 Cloud Kernel 6.8",
	},
	{
		Alias:       "ubuntu:5.15",
		Version:     "5.15.0-generic",
		Distro:      "ubuntu-22.04",
		Arch:        "arm64",
		KernelURL:   "https://cloud-images.ubuntu.com/jammy/current/unpacked/jammy-server-cloudimg-arm64-vmlinuz-generic",
		InitrdURL:   "https://cloud-images.ubuntu.com/jammy/current/unpacked/jammy-server-cloudimg-arm64-initrd-generic",
		Cmdline:     DefaultCmdline,
		Description: "Ubuntu 22.04 LTS (Jammy) Generic ARM64 Cloud Kernel 5.15",
	},
	{
		Alias:       "ubuntu:6.11",
		Version:     "6.11.0-generic",
		Distro:      "ubuntu-24.10",
		Arch:        "arm64",
		KernelURL:   "https://cloud-images.ubuntu.com/releases/oracular/release/unpacked/ubuntu-24.10-server-cloudimg-arm64-vmlinuz-generic",
		InitrdURL:   "https://cloud-images.ubuntu.com/releases/oracular/release/unpacked/ubuntu-24.10-server-cloudimg-arm64-initrd-generic",
		Cmdline:     DefaultCmdline,
		Description: "Ubuntu 24.10 (Oracular) Generic ARM64 Cloud Kernel 6.11",
	},
	{
		Alias:       "alpine:6.18-virt",
		Version:     "6.18-virt",
		Distro:      "alpine-3.24",
		Arch:        "arm64",
		KernelURL:   "https://dl-cdn.alpinelinux.org/alpine/v3.24/releases/aarch64/netboot/vmlinuz-virt",
		InitrdURL:   "https://dl-cdn.alpinelinux.org/alpine/v3.24/releases/aarch64/netboot/initramfs-virt",
		Cmdline:     DefaultCmdline,
		Description: "Alpine 3.24 Virt ARM64 Kernel 6.18 (lightweight hypervisor kernel)",
	},
	{
		Alias:       "alpine:6.12-virt",
		Version:     "6.12-virt",
		Distro:      "alpine-3.21",
		Arch:        "arm64",
		KernelURL:   "https://dl-cdn.alpinelinux.org/alpine/v3.21/releases/aarch64/netboot/vmlinuz-virt",
		InitrdURL:   "https://dl-cdn.alpinelinux.org/alpine/v3.21/releases/aarch64/netboot/initramfs-virt",
		Cmdline:     DefaultCmdline,
		Description: "Alpine 3.21 LTS Virt ARM64 Kernel 6.12",
	},
	{
		Alias:       "alpine:6.6-virt",
		Version:     "6.6-virt",
		Distro:      "alpine-3.20",
		Arch:        "arm64",
		KernelURL:   "https://dl-cdn.alpinelinux.org/alpine/v3.20/releases/aarch64/netboot/vmlinuz-virt",
		InitrdURL:   "https://dl-cdn.alpinelinux.org/alpine/v3.20/releases/aarch64/netboot/initramfs-virt",
		Cmdline:     DefaultCmdline,
		Description: "Alpine 3.20 LTS Virt ARM64 Kernel 6.6",
	},

	// --- AMD64 (x86_64) Kernels ---
	{
		Alias:       "ubuntu:6.8",
		Version:     "6.8.0-generic",
		Distro:      "ubuntu-24.04",
		Arch:        "amd64",
		KernelURL:   "https://cloud-images.ubuntu.com/noble/current/unpacked/noble-server-cloudimg-amd64-vmlinuz-generic",
		InitrdURL:   "https://cloud-images.ubuntu.com/noble/current/unpacked/noble-server-cloudimg-amd64-initrd-generic",
		Cmdline:     DefaultCmdline,
		Description: "Ubuntu 24.04 LTS (Noble) Generic AMD64 Cloud Kernel 6.8",
	},
	{
		Alias:       "ubuntu:5.15",
		Version:     "5.15.0-generic",
		Distro:      "ubuntu-22.04",
		Arch:        "amd64",
		KernelURL:   "https://cloud-images.ubuntu.com/jammy/current/unpacked/jammy-server-cloudimg-amd64-vmlinuz-generic",
		InitrdURL:   "https://cloud-images.ubuntu.com/jammy/current/unpacked/jammy-server-cloudimg-amd64-initrd-generic",
		Cmdline:     DefaultCmdline,
		Description: "Ubuntu 22.04 LTS (Jammy) Generic AMD64 Cloud Kernel 5.15",
	},
	{
		Alias:       "ubuntu:6.11",
		Version:     "6.11.0-generic",
		Distro:      "ubuntu-24.10",
		Arch:        "amd64",
		KernelURL:   "https://cloud-images.ubuntu.com/releases/oracular/release/unpacked/ubuntu-24.10-server-cloudimg-amd64-vmlinuz-generic",
		InitrdURL:   "https://cloud-images.ubuntu.com/releases/oracular/release/unpacked/ubuntu-24.10-server-cloudimg-amd64-initrd-generic",
		Cmdline:     DefaultCmdline,
		Description: "Ubuntu 24.10 (Oracular) Generic AMD64 Cloud Kernel 6.11",
	},
	{
		Alias:       "alpine:6.18-virt",
		Version:     "6.18-virt",
		Distro:      "alpine-3.24",
		Arch:        "amd64",
		KernelURL:   "https://dl-cdn.alpinelinux.org/alpine/v3.24/releases/x86_64/netboot/vmlinuz-virt",
		InitrdURL:   "https://dl-cdn.alpinelinux.org/alpine/v3.24/releases/x86_64/netboot/initramfs-virt",
		Cmdline:     DefaultCmdline,
		Description: "Alpine 3.24 Virt AMD64 Kernel 6.18 (lightweight hypervisor kernel)",
	},
	{
		Alias:       "alpine:6.12-virt",
		Version:     "6.12-virt",
		Distro:      "alpine-3.21",
		Arch:        "amd64",
		KernelURL:   "https://dl-cdn.alpinelinux.org/alpine/v3.21/releases/x86_64/netboot/vmlinuz-virt",
		InitrdURL:   "https://dl-cdn.alpinelinux.org/alpine/v3.21/releases/x86_64/netboot/initramfs-virt",
		Cmdline:     DefaultCmdline,
		Description: "Alpine 3.21 LTS Virt AMD64 Kernel 6.12",
	},
	{
		Alias:       "alpine:6.6-virt",
		Version:     "6.6-virt",
		Distro:      "alpine-3.20",
		Arch:        "amd64",
		KernelURL:   "https://dl-cdn.alpinelinux.org/alpine/v3.20/releases/x86_64/netboot/vmlinuz-virt",
		InitrdURL:   "https://dl-cdn.alpinelinux.org/alpine/v3.20/releases/x86_64/netboot/initramfs-virt",
		Cmdline:     DefaultCmdline,
		Description: "Alpine 3.20 LTS Virt AMD64 Kernel 6.6",
	},
}

func ListEntries(archFilter string) []Entry {
	filter := strings.ToLower(strings.TrimSpace(archFilter))
	if filter != "" && filter != "all" {
		filter = config.NormalizeArch(filter)
	}
	var out []Entry
	for _, e := range Catalog {
		if filter != "" && filter != "all" && e.Arch != filter {
			continue
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Arch != out[j].Arch {
			return out[i].Arch < out[j].Arch
		}
		return out[i].Alias < out[j].Alias
	})
	return out
}

func CacheDir() string {
	return filepath.Join(config.BaseDir(), "cache", "kernels")
}

func safeName(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '.', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	res := strings.Trim(b.String(), "-")
	if res == "" {
		return "custom"
	}
	return res
}

func inferArchFromURL(u string) string {
	low := strings.ToLower(u)
	switch {
	case strings.Contains(low, "amd64"), strings.Contains(low, "x86_64"), strings.Contains(low, "x64"):
		return "amd64"
	case strings.Contains(low, "arm64"), strings.Contains(low, "aarch64"):
		return "arm64"
	default:
		return config.NormalizeArch(runtime.GOARCH)
	}
}

func inferCompanionInitrdURL(kernelURL string) string {
	switch {
	case strings.Contains(kernelURL, "-vmlinuz-"):
		return strings.Replace(kernelURL, "-vmlinuz-", "-initrd-", 1)
	case strings.HasSuffix(kernelURL, "/vmlinuz-virt"):
		return strings.TrimSuffix(kernelURL, "/vmlinuz-virt") + "/initramfs-virt"
	case strings.HasSuffix(kernelURL, "/vmlinuz-lts"):
		return strings.TrimSuffix(kernelURL, "/vmlinuz-lts") + "/initramfs-lts"
	default:
		return ""
	}
}

func canonicalAlias(alias string) string {
	norm := strings.ToLower(strings.TrimSpace(alias))
	switch norm {
	case "ubuntu", "ubuntu:24.04", "ubuntu:noble", "6.8":
		return "ubuntu:6.8"
	case "ubuntu:22.04", "ubuntu:jammy", "5.15":
		return "ubuntu:5.15"
	case "ubuntu:24.10", "ubuntu:oracular", "6.11":
		return "ubuntu:6.11"
	case "alpine", "alpine:latest", "alpine:3.24", "alpine:3.25", "6.18":
		return "alpine:6.18-virt"
	case "alpine:3.21", "6.12":
		return "alpine:6.12-virt"
	case "alpine:3.20", "6.6":
		return "alpine:6.6-virt"
	default:
		return norm
	}
}

// Resolve resolves a kernel reference into an Entry for the requested architecture
// (defaults to arm64). References may also include an explicit architecture suffix
// such as "ubuntu:6.8/amd64" or "alpine:6.18-virt/arm64".
func Resolve(ref string, archOpt ...string) (Entry, error) {
	trimmed := strings.TrimSpace(ref)
	if trimmed == "" {
		return Entry{}, fmt.Errorf("kernel reference is empty")
	}

	targetArch := "arm64"
	if len(archOpt) > 0 && strings.TrimSpace(archOpt[0]) != "" {
		targetArch = config.NormalizeArch(archOpt[0])
	}

	if !strings.HasPrefix(trimmed, "http://") && !strings.HasPrefix(trimmed, "https://") && !strings.HasPrefix(trimmed, "/") && !strings.HasPrefix(trimmed, "~/") {
		if idx := strings.LastIndex(trimmed, "/"); idx > 0 {
			maybeArch := config.NormalizeArch(trimmed[idx+1:])
			if maybeArch == "arm64" || maybeArch == "amd64" {
				targetArch = maybeArch
				trimmed = trimmed[:idx]
			}
		}
	}

	norm := canonicalAlias(trimmed)
	for _, e := range Catalog {
		if e.Alias == norm && e.Arch == targetArch {
			return e, nil
		}
	}

	if strings.HasPrefix(trimmed, "http://") || strings.HasPrefix(trimmed, "https://") {
		base := path.Base(trimmed)
		arch := inferArchFromURL(trimmed)
		if len(archOpt) > 0 && strings.TrimSpace(archOpt[0]) != "" {
			arch = inferArchFromURL(trimmed)
		}
		return Entry{
			Alias:       base,
			Version:     "custom-url",
			Distro:      "custom",
			Arch:        arch,
			KernelURL:   trimmed,
			InitrdURL:   inferCompanionInitrdURL(trimmed),
			Cmdline:     DefaultCmdline,
			Description: fmt.Sprintf("Remote Custom %s Kernel (%s)", strings.ToUpper(arch), trimmed),
		}, nil
	}

	expanded := config.ExpandPath(trimmed)
	for _, dirName := range []string{safeName(trimmed + "-" + targetArch), safeName(trimmed)} {
		cachedDir := filepath.Join(CacheDir(), dirName)
		if info, err := os.Stat(filepath.Join(cachedDir, "vmlinux")); err == nil && !info.IsDir() {
			initrd := filepath.Join(cachedDir, "initrd")
			if _, err := os.Stat(initrd); err != nil {
				initrd = ""
			}
			return Entry{
				Alias:       trimmed,
				Version:     "cached",
				Distro:      "local",
				Arch:        targetArch,
				KernelURL:   filepath.Join(cachedDir, "vmlinux"),
				InitrdURL:   initrd,
				Cmdline:     DefaultCmdline,
				Description: "Cached Local Kernel",
			}, nil
		}
	}

	if info, err := os.Stat(expanded); err == nil && !info.IsDir() {
		return Entry{
			Alias:       filepath.Base(expanded),
			Version:     "local",
			Distro:      "local",
			Arch:        targetArch,
			KernelURL:   expanded,
			Cmdline:     DefaultCmdline,
			Description: "Local Kernel File",
		}, nil
	}
	return Entry{}, fmt.Errorf("unknown kernel %q for arch %s (specify a 'voyager kernel list' alias, an http(s):// URL, or an existing local file path)", ref, targetArch)
}

func IsCached(aliasOrRef string, archOpt ...string) (LocalPaths, bool) {
	e, err := Resolve(aliasOrRef, archOpt...)
	if err != nil {
		return LocalPaths{}, false
	}
	dir := entryCacheDir(e)
	kPath := filepath.Join(dir, "vmlinux")
	if info, err := os.Stat(kPath); err != nil || info.Size() == 0 {
		return LocalPaths{}, false
	}
	lp := LocalPaths{
		Alias:      e.Alias,
		Arch:       e.Arch,
		KernelPath: kPath,
		Cmdline:    e.Cmdline,
	}
	iPath := filepath.Join(dir, "initrd")
	if info, err := os.Stat(iPath); err == nil && info.Size() > 0 {
		lp.InitrdPath = iPath
	}
	return lp, true
}

func entryCacheDir(e Entry) string {
	key := e.Alias + "-" + e.Arch
	if e.Version == "custom-url" {
		key = safeName(e.KernelURL)
	}
	return filepath.Join(CacheDir(), safeName(key))
}

// Pull downloads (or copies) a kernel and optional initrd into ~/.voyager/cache/kernels/<name>-<arch>/
// and normalizes compressed ARM64 kernel images (gzip or EFI zboot) or AMD64 bzImage
// into a bootable kernel image.
func Pull(ref string, customInitrd string, prog image.Progress, archOpt ...string) (*LocalPaths, error) {
	e, err := Resolve(ref, archOpt...)
	if err != nil {
		return nil, err
	}
	if customInitrd != "" {
		e.InitrdURL = customInitrd
	}

	dir := entryCacheDir(e)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, err
	}

	labelSuffix := fmt.Sprintf("%s (%s)", e.Alias, e.Arch)
	kernelOut := filepath.Join(dir, "vmlinux")
	if info, err := os.Stat(kernelOut); err != nil || info.Size() == 0 {
		rawDownload := filepath.Join(dir, "vmlinuz.download")
		if err := fetchSource(e.KernelURL, rawDownload, "downloading kernel "+labelSuffix, prog); err != nil {
			return nil, fmt.Errorf("fetch kernel %s: %w", e.KernelURL, err)
		}
		if prog != nil {
			prog("extracting "+e.Arch+" kernel image", -1, -1)
		}
		if err := unpackKernel(rawDownload, kernelOut); err != nil {
			_ = os.Remove(rawDownload)
			return nil, fmt.Errorf("unpack kernel: %w", err)
		}
		_ = os.Remove(rawDownload)
	}

	lp := &LocalPaths{
		Alias:      e.Alias,
		Arch:       e.Arch,
		KernelPath: kernelOut,
		Cmdline:    e.Cmdline,
	}

	if e.InitrdURL != "" {
		initrdOut := filepath.Join(dir, "initrd")
		if info, err := os.Stat(initrdOut); err != nil || info.Size() == 0 {
			tmpInitrd := initrdOut + ".tmp"
			if err := fetchSource(e.InitrdURL, tmpInitrd, "downloading initrd "+labelSuffix, prog); err != nil {
				return nil, fmt.Errorf("fetch initrd %s: %w", e.InitrdURL, err)
			}
			if err := os.Rename(tmpInitrd, initrdOut); err != nil {
				return nil, err
			}
		}
		lp.InitrdPath = initrdOut
	}

	return lp, nil
}

// DetectKernelFileArch inspects the binary header of an unpacked kernel image
// and returns "arm64", "amd64", or "unknown".
func DetectKernelFileArch(kernelPath string) string {
	f, err := os.Open(kernelPath)
	if err != nil {
		return "unknown"
	}
	defer f.Close()
	hdr := make([]byte, 1024)
	n, err := f.Read(hdr)
	if err != nil || n < 64 {
		return "unknown"
	}
	hdr = hdr[:n]

	// Uncompressed ARM64 Linux Image has magic "ARM\x64" at offset 0x38
	if bytes.Equal(hdr[0x38:0x3c], []byte("ARM\x64")) {
		return "arm64"
	}
	// x86_64 bzImage has magic "HdrS" at offset 0x202
	if len(hdr) >= 0x206 && bytes.Equal(hdr[0x202:0x206], []byte("HdrS")) {
		return "amd64"
	}
	// PE/COFF image (check machine type at PE header + 4)
	if bytes.Equal(hdr[0:2], []byte("MZ")) {
		peOff := int(binary.LittleEndian.Uint32(hdr[0x3c:0x40]))
		if peOff > 0 && peOff+6 <= len(hdr) && bytes.Equal(hdr[peOff:peOff+4], []byte{'P', 'E', 0, 0}) {
			machine := binary.LittleEndian.Uint16(hdr[peOff+4 : peOff+6])
			switch machine {
			case 0xaa64:
				return "arm64"
			case 0x8664:
				return "amd64"
			}
		}
	}
	return "unknown"
}

func fetchSource(src, dst, label string, prog image.Progress) error {
	if strings.HasPrefix(src, "http://") || strings.HasPrefix(src, "https://") {
		return downloadHTTP(src, dst, label, prog)
	}
	expanded := config.ExpandPath(src)
	in, err := os.Open(expanded)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}

func downloadHTTP(url, dest, label string, prog image.Progress) error {
	client := &http.Client{Timeout: 30 * time.Minute}
	resp, err := client.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("HTTP %d from %s", resp.StatusCode, url)
	}
	out, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer out.Close()

	total := resp.ContentLength
	buf := make([]byte, 128*1024)
	var done int64
	lastTick := time.Now()
	if prog != nil {
		prog(label, 0, total)
	}
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := out.Write(buf[:n]); werr != nil {
				return werr
			}
			done += int64(n)
			if prog != nil && time.Since(lastTick) >= 120*time.Millisecond {
				prog(label, done, total)
				lastTick = time.Now()
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return rerr
		}
	}
	if prog != nil {
		prog(label, done, total)
	}
	return nil
}

func unpackKernel(srcPath, dstPath string) error {
	data, err := os.ReadFile(srcPath)
	if err != nil {
		return err
	}
	if len(data) < 16 {
		return fmt.Errorf("kernel file too small (%d bytes)", len(data))
	}

	// Case 1: Gzip-compressed kernel image
	if data[0] == 0x1f && data[1] == 0x8b {
		zr, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return err
		}
		defer zr.Close()
		raw, err := io.ReadAll(zr)
		if err != nil {
			return err
		}
		return writeTemporaryAndRename(raw, dstPath)
	}

	// Case 2: ARM64 EFI zboot image ("MZ\x00\x00" + "zimg" at offset 4)
	if len(data) >= 16 && bytes.Equal(data[:4], []byte{'M', 'Z', 0, 0}) && bytes.Equal(data[4:8], []byte("zimg")) {
		payloadOff := binary.LittleEndian.Uint32(data[8:12])
		payloadSize := binary.LittleEndian.Uint32(data[12:16])
		if uint64(payloadOff)+uint64(payloadSize) <= uint64(len(data)) {
			payload := data[payloadOff : payloadOff+payloadSize]
			if len(payload) >= 2 && payload[0] == 0x1f && payload[1] == 0x8b {
				zr, err := gzip.NewReader(bytes.NewReader(payload))
				if err != nil {
					return err
				}
				defer zr.Close()
				raw, err := io.ReadAll(zr)
				if err != nil {
					return err
				}
				return writeTemporaryAndRename(raw, dstPath)
			}
		}
	}

	// Case 3: Uncompressed ARM64 Image or x86_64 bzImage
	return writeTemporaryAndRename(data, dstPath)
}

func writeTemporaryAndRename(data []byte, dstPath string) error {
	tmp := dstPath + ".tmp"
	if err := os.WriteFile(tmp, data, 0644); err != nil {
		return err
	}
	return os.Rename(tmp, dstPath)
}
