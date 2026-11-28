package image

import (
	"archive/tar"
	"compress/gzip"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"voyager/pkg/config"
)

type Progress func(stage string, done, total int64)

func report(prog Progress, stage string, done, total int64) {
	if prog != nil {
		prog(stage, done, total)
	}
}

type Template struct {
	Alias       string `json:"alias"`
	Distro      string `json:"distro"`
	Release     string `json:"release"`
	Arch        string `json:"arch"`
	URL         string `json:"url"`
	Format      string `json:"format"` // "raw", "tar.xz", "tar.gz", "qcow2"
	Description string `json:"description"`
}

var Catalog = []Template{
	// ARM64 templates
	{
		Alias:       "debian:bookworm",
		Distro:      "debian",
		Release:     "bookworm (12)",
		Arch:        "arm64",
		URL:         "https://cloud.debian.org/images/cloud/bookworm/latest/debian-12-genericcloud-arm64.tar.xz",
		Format:      "tar.xz",
		Description: "Debian 12 (Bookworm) Official ARM64 Cloud Image",
	},
	{
		Alias:       "debian:trixie",
		Distro:      "debian",
		Release:     "trixie (13)",
		Arch:        "arm64",
		URL:         "https://cloud.debian.org/images/cloud/trixie/daily/latest/debian-13-genericcloud-arm64-daily.raw",
		Format:      "raw",
		Description: "Debian 13 (Trixie) Official ARM64 Cloud Image",
	},
	{
		Alias:       "ubuntu:24.04",
		Distro:      "ubuntu",
		Release:     "noble (24.04 LTS)",
		Arch:        "arm64",
		URL:         "https://cloud-images.ubuntu.com/noble/current/noble-server-cloudimg-arm64.img",
		Format:      "qcow2",
		Description: "Ubuntu 24.04 LTS (Noble Numbat) ARM64 Cloud Image",
	},
	{
		Alias:       "ubuntu:22.04",
		Distro:      "ubuntu",
		Release:     "jammy (22.04 LTS)",
		Arch:        "arm64",
		URL:         "https://cloud-images.ubuntu.com/jammy/current/jammy-server-cloudimg-arm64.img",
		Format:      "qcow2",
		Description: "Ubuntu 22.04 LTS (Jammy Jellyfish) ARM64 Cloud Image",
	},
	{
		Alias:       "alpine:3.20",
		Distro:      "alpine",
		Release:     "3.20",
		Arch:        "arm64",
		URL:         "https://dl-cdn.alpinelinux.org/alpine/v3.20/releases/cloud/nocloud_alpine-3.20.3-aarch64-uefi-cloudinit-r0.qcow2",
		Format:      "qcow2",
		Description: "Alpine Linux 3.20 UEFI Cloud-Init ARM64",
	},

	// AMD64 (x86_64) templates
	{
		Alias:       "debian:bookworm",
		Distro:      "debian",
		Release:     "bookworm (12)",
		Arch:        "amd64",
		URL:         "https://cloud.debian.org/images/cloud/bookworm/latest/debian-12-genericcloud-amd64.tar.xz",
		Format:      "tar.xz",
		Description: "Debian 12 (Bookworm) Official AMD64 Cloud Image",
	},
	{
		Alias:       "debian:trixie",
		Distro:      "debian",
		Release:     "trixie (13)",
		Arch:        "amd64",
		URL:         "https://cloud.debian.org/images/cloud/trixie/daily/latest/debian-13-genericcloud-amd64-daily.raw",
		Format:      "raw",
		Description: "Debian 13 (Trixie) Official AMD64 Cloud Image",
	},
	{
		Alias:       "ubuntu:24.04",
		Distro:      "ubuntu",
		Release:     "noble (24.04 LTS)",
		Arch:        "amd64",
		URL:         "https://cloud-images.ubuntu.com/noble/current/noble-server-cloudimg-amd64.img",
		Format:      "qcow2",
		Description: "Ubuntu 24.04 LTS (Noble Numbat) AMD64 Cloud Image",
	},
	{
		Alias:       "ubuntu:22.04",
		Distro:      "ubuntu",
		Release:     "jammy (22.04 LTS)",
		Arch:        "amd64",
		URL:         "https://cloud-images.ubuntu.com/jammy/current/jammy-server-cloudimg-amd64.img",
		Format:      "qcow2",
		Description: "Ubuntu 22.04 LTS (Jammy Jellyfish) AMD64 Cloud Image",
	},
	{
		Alias:       "alpine:3.20",
		Distro:      "alpine",
		Release:     "3.20",
		Arch:        "amd64",
		URL:         "https://dl-cdn.alpinelinux.org/alpine/v3.20/releases/cloud/nocloud_alpine-3.20.3-x86_64-uefi-cloudinit-r0.qcow2",
		Format:      "qcow2",
		Description: "Alpine Linux 3.20 UEFI Cloud-Init AMD64",
	},
}

// Registry preserves backwards-compatible map access for default (arm64) templates.
var Registry = func() map[string]Template {
	m := make(map[string]Template)
	for _, t := range Catalog {
		if t.Arch == "arm64" {
			m[t.Alias] = t
		}
		m[t.Alias+"/"+t.Arch] = t
	}
	return m
}()

// ListCatalog returns image templates filtered by architecture ("arm64", "amd64", or "" / "all" for all).
func ListCatalog(arch string) []Template {
	norm := strings.ToLower(strings.TrimSpace(arch))
	if norm == "" || norm == "all" {
		out := make([]Template, len(Catalog))
		copy(out, Catalog)
		return out
	}
	targetArch := config.NormalizeArch(norm)
	var out []Template
	for _, t := range Catalog {
		if t.Arch == targetArch {
			out = append(out, t)
		}
	}
	return out
}

func Resolve(name string, arch ...string) (Template, error) {
	targetArch := "arm64"
	if len(arch) > 0 && strings.TrimSpace(arch[0]) != "" {
		targetArch = config.NormalizeArch(arch[0])
		if targetArch == "" {
			return Template{}, fmt.Errorf("unsupported image arch %q (supported: arm64, amd64)", arch[0])
		}
	}

	raw := strings.TrimSpace(name)
	norm := strings.ToLower(raw)
	if strings.HasSuffix(norm, "/arm64") || strings.HasSuffix(norm, "-arm64") {
		targetArch = "arm64"
		norm = strings.TrimSuffix(strings.TrimSuffix(norm, "/arm64"), "-arm64")
	} else if strings.HasSuffix(norm, "/amd64") || strings.HasSuffix(norm, "-amd64") || strings.HasSuffix(norm, "/x86_64") {
		targetArch = "amd64"
		norm = strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(norm, "/amd64"), "-amd64"), "/x86_64")
	}

	switch norm {
	case "debian", "debian:12", "debian:latest":
		norm = "debian:bookworm"
	case "debian:13":
		norm = "debian:trixie"
	case "ubuntu", "ubuntu:noble", "ubuntu:latest":
		norm = "ubuntu:24.04"
	case "ubuntu:jammy":
		norm = "ubuntu:22.04"
	case "alpine", "alpine:latest":
		norm = "alpine:3.20"
	}

	for _, tpl := range Catalog {
		if tpl.Alias == norm && tpl.Arch == targetArch {
			return tpl, nil
		}
	}

	if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") || strings.HasPrefix(raw, "/") {
		fmtType := "raw"
		if strings.HasSuffix(raw, ".qcow2") || strings.HasSuffix(raw, ".img") {
			fmtType = "qcow2"
		} else if strings.HasSuffix(raw, ".tar.xz") {
			fmtType = "tar.xz"
		} else if strings.HasSuffix(raw, ".tar.gz") {
			fmtType = "tar.gz"
		}
		return Template{
			Alias:       raw,
			Distro:      "custom",
			Release:     "custom",
			Arch:        targetArch,
			URL:         raw,
			Format:      fmtType,
			Description: "Custom Image Source",
		}, nil
	}
	return Template{}, fmt.Errorf("unsupported image template %q for arch %s (run 'voyager images' to see available templates)", name, targetArch)
}

func CacheDir() string {
	return filepath.Join(config.BaseDir(), "cache", "images")
}

func safeFileName(alias string) string {
	var b strings.Builder
	for _, r := range alias {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '.', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	return b.String()
}

func EnsureBaseRawImage(imageName string, prog Progress, arch ...string) (string, error) {
	// Note: Apple Virtualization.framework on Apple Silicon boots an ARM64 EFI/kernel root disk,
	// while arch: amd64 VMs run x86_64 binaries via Rosetta 2 on top of the ARM64 kernel.
	// If an explicit /amd64 suffix is requested on the image name, honor it; otherwise default
	// base bootable disk to arm64 unless explicitly specified in imageName.
	tpl, err := Resolve(imageName, arch...)
	if err != nil {
		return "", err
	}
	if strings.HasPrefix(tpl.URL, "/") {
		return tpl.URL, nil
	}
	if err := os.MkdirAll(CacheDir(), 0755); err != nil {
		return "", err
	}
	cacheKey := tpl.Alias
	if tpl.Arch != "" && tpl.Arch != "arm64" {
		cacheKey = tpl.Alias + "-" + tpl.Arch
	}
	safeName := safeFileName(cacheKey)
	rawPath := filepath.Join(CacheDir(), safeName+".raw")
	if info, err := os.Stat(rawPath); err == nil && info.Size() > 0 {
		report(prog, fmt.Sprintf("using cached image %s (%s)", tpl.Alias, tpl.Arch), -1, -1)
		return rawPath, nil
	}

	dlPath := filepath.Join(CacheDir(), safeName+"."+tpl.Format)
	label := fmt.Sprintf("downloading %s (%s)", tpl.Alias, tpl.Arch)
	if err := downloadFile(tpl.URL, dlPath, label, prog); err != nil {
		return "", err
	}

	switch tpl.Format {
	case "raw":
		if err := os.Rename(dlPath, rawPath); err != nil {
			return "", err
		}
	case "tar.gz":
		report(prog, "extracting "+tpl.Alias, -1, -1)
		if err := extractTarGzRaw(dlPath, rawPath); err != nil {
			return "", err
		}
		_ = os.Remove(dlPath)
	case "tar.xz":
		report(prog, "extracting "+tpl.Alias, -1, -1)
		if err := extractTarXzRaw(dlPath, rawPath); err != nil {
			return "", err
		}
		_ = os.Remove(dlPath)
	case "qcow2":
		qemuImg, err := exec.LookPath("qemu-img")
		if err != nil {
			return "", fmt.Errorf("image %s is qcow2 format; install qemu-img or use debian:bookworm (native raw)", tpl.Alias)
		}
		report(prog, "converting "+tpl.Alias+" to raw", -1, -1)
		cmd := exec.Command(qemuImg, "convert", "-f", "qcow2", "-O", "raw", dlPath, rawPath)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			return "", fmt.Errorf("qemu-img convert failed: %w", err)
		}
		_ = os.Remove(dlPath)
	default:
		return "", fmt.Errorf("unsupported format: %s", tpl.Format)
	}
	return rawPath, nil
}

func CreateEmptyDisk(path string, sizeBytes int64) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := f.Truncate(sizeBytes); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func CloneAndResizeDisk(baseRawPath, targetDiskPath string, sizeBytes uint64) error {
	if err := os.MkdirAll(filepath.Dir(targetDiskPath), 0755); err != nil {
		return err
	}
	if err := copyFile(baseRawPath, targetDiskPath); err != nil {
		return err
	}
	info, err := os.Stat(targetDiskPath)
	if err != nil {
		return err
	}
	if uint64(info.Size()) < sizeBytes {
		if err := os.Truncate(targetDiskPath, int64(sizeBytes)); err != nil {
			return fmt.Errorf("resize disk failed: %w", err)
		}
	}
	return nil
}

func downloadFile(url, dest, label string, prog Progress) error {
	tmp := dest + ".part"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	defer out.Close()

	resp, err := http.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d downloading %s", resp.StatusCode, url)
	}

	total := resp.ContentLength
	report(prog, label, 0, total)

	buf := make([]byte, 64*1024)
	var done int64
	last := time.Now()
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := out.Write(buf[:n]); werr != nil {
				return werr
			}
			done += int64(n)
			if time.Since(last) >= 80*time.Millisecond {
				report(prog, label, done, total)
				last = time.Now()
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return rerr
		}
	}
	report(prog, label, done, total)
	out.Close()
	return os.Rename(tmp, dest)
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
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

func extractTarXzRaw(tarXzPath, rawOut string) error {
	tmpDir, err := os.MkdirTemp(filepath.Dir(rawOut), ".extract-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)

	cmd := exec.Command("tar", "-xJf", tarXzPath, "-C", tmpDir)
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("tar extract failed: %w", err)
	}
	entries, err := os.ReadDir(tmpDir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".raw") {
			return os.Rename(filepath.Join(tmpDir, e.Name()), rawOut)
		}
	}
	return fmt.Errorf("no .raw disk found in archive")
}

func extractTarGzRaw(tarGzPath, rawOut string) error {
	f, err := os.Open(tarGzPath)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if strings.HasSuffix(hdr.Name, ".raw") {
			out, err := os.Create(rawOut)
			if err != nil {
				return err
			}
			_, err = io.Copy(out, tr)
			out.Close()
			return err
		}
	}
	return fmt.Errorf("no .raw disk found in archive")
}
