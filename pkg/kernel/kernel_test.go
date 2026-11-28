package kernel

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func TestResolveCatalogAndURL(t *testing.T) {
	eArm, err := Resolve("ubuntu:6.8", "arm64")
	if err != nil {
		t.Fatalf("Resolve(ubuntu:6.8, arm64) failed: %v", err)
	}
	if eArm.Arch != "arm64" || eArm.InitrdURL == "" || eArm.KernelURL == "" {
		t.Fatalf("expected arm64 entry with non-empty URLs: %+v", eArm)
	}

	eAmd, err := Resolve("ubuntu:6.8/amd64")
	if err != nil {
		t.Fatalf("Resolve(ubuntu:6.8/amd64) failed: %v", err)
	}
	if eAmd.Arch != "amd64" {
		t.Fatalf("expected amd64 entry, got %+v", eAmd)
	}

	u := "https://cloud-images.ubuntu.com/noble/current/unpacked/noble-server-cloudimg-amd64-vmlinuz-generic"
	eu, err := Resolve(u)
	if err != nil {
		t.Fatalf("Resolve(url) failed: %v", err)
	}
	if eu.Arch != "amd64" {
		t.Fatalf("expected inferred arch amd64, got %q", eu.Arch)
	}
	expectedInitrd := "https://cloud-images.ubuntu.com/noble/current/unpacked/noble-server-cloudimg-amd64-initrd-generic"
	if eu.InitrdURL != expectedInitrd {
		t.Fatalf("expected companion initrd %q, got %q", expectedInitrd, eu.InitrdURL)
	}
}

func TestUnpackKernelAndDetectArch(t *testing.T) {
	tmp := t.TempDir()
	rawKernel := make([]byte, 128)
	copy(rawKernel[0x38:], []byte("ARM\x64"))

	// 1. Gzip-compressed kernel
	var gzBuf bytes.Buffer
	gz := gzip.NewWriter(&gzBuf)
	if _, err := gz.Write(rawKernel); err != nil {
		t.Fatal(err)
	}
	_ = gz.Close()

	gzSrc := filepath.Join(tmp, "vmlinuz.gz")
	if err := os.WriteFile(gzSrc, gzBuf.Bytes(), 0644); err != nil {
		t.Fatal(err)
	}
	gzDst := filepath.Join(tmp, "vmlinux.from_gz")
	if err := unpackKernel(gzSrc, gzDst); err != nil {
		t.Fatalf("unpack gzip kernel failed: %v", err)
	}
	got, err := os.ReadFile(gzDst)
	if err != nil || !bytes.Equal(got, rawKernel) {
		t.Fatalf("unexpected unpacked gzip kernel content")
	}
	if gotArch := DetectKernelFileArch(gzDst); gotArch != "arm64" {
		t.Fatalf("expected detected arch arm64, got %q", gotArch)
	}

	// 2. EFI zboot wrapped gzip kernel
	header := make([]byte, 64)
	copy(header[0:4], []byte{'M', 'Z', 0, 0})
	copy(header[4:8], []byte("zimg"))
	binary.LittleEndian.PutUint32(header[8:12], 64)
	binary.LittleEndian.PutUint32(header[12:16], uint32(gzBuf.Len()))
	copy(header[24:28], []byte("gzip"))
	zbootBytes := append(header, gzBuf.Bytes()...)

	zbSrc := filepath.Join(tmp, "vmlinuz.zboot")
	if err := os.WriteFile(zbSrc, zbootBytes, 0644); err != nil {
		t.Fatal(err)
	}
	zbDst := filepath.Join(tmp, "vmlinux.from_zboot")
	if err := unpackKernel(zbSrc, zbDst); err != nil {
		t.Fatalf("unpack zboot kernel failed: %v", err)
	}
	gotZb, err := os.ReadFile(zbDst)
	if err != nil || !bytes.Equal(gotZb, rawKernel) {
		t.Fatalf("unexpected unpacked zboot kernel content")
	}

	// 3. x86_64 bzImage magic detection ("HdrS" at 0x202)
	bzImg := make([]byte, 0x300)
	copy(bzImg[0x202:0x206], []byte("HdrS"))
	bzPath := filepath.Join(tmp, "vmlinuz.amd64")
	if err := os.WriteFile(bzPath, bzImg, 0644); err != nil {
		t.Fatal(err)
	}
	if gotArch := DetectKernelFileArch(bzPath); gotArch != "amd64" {
		t.Fatalf("expected detected arch amd64, got %q", gotArch)
	}
}
