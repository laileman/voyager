<div align="center">

# Voyager

**Lightweight, Declarative ARM64 Linux Virtual Machines on Apple Silicon**

*A fast, headless OrbStack-style VM engine powered by Apple `Virtualization.framework` & `vmnet`*

[![Platform](https://img.shields.io/badge/platform-macOS%20(Apple%20Silicon)-000000?logo=apple&logoColor=white)](#requirements)
[![Hypervisor](https://img.shields.io/badge/hypervisor-Virtualization.framework-0A84FF)](#architecture)
[![Networking](https://img.shields.io/badge/network-Shared%20Layer--2%20(vmnet)-30D158)](#layer-2-networking)
[![License](https://img.shields.io/badge/license-MIT-blue)](#license)

</div>

---

**Voyager** runs lightweight ARM64 Linux virtual machines natively on macOS using Apple's `Virtualization.framework`. Every VM is defined declaratively in a single YAML manifest—complete with **multi-bridge Layer-2 networking**, **VirtioFS host directory mounts**, **raw block disks**, **Unix domain socket bridging**, and **Cloud-Init automation**.

## ✨ Highlights

- **Native Apple Silicon Speed** — Direct EFI boot on `Virtualization.framework` (`vz`) with sub-second hypervisor startup and minimal memory overhead.
- **Shared Layer-2 Networking (`vmnet`)** — True L2 bridges (`bridge100`, `bridge101`, …) shared between macOS and Linux VMs. Ping or connect directly to VM static IPs or DHCP leases from your Mac without port forwarding.
- **Declarative Multi-Subnet Management** — Reconcile custom `/24` L2 segments and static IP ranges via `voyager net apply -f examples/net.yaml`.
- **Transparent Unix Socket Bridging** — Expose guest Unix sockets (such as `/var/run/docker.sock`) directly onto your macOS host (`~/.voyager/sockets/<vm>/docker.sock`), automatically restored across `stop` / `start` cycles.
- **VirtioFS Directory Sharing** — High-performance host-to-guest filesystem mounts with read-only or read-write access and automatic `/etc/fstab` configuration.
- **Multi-Disk Block Storage** — Attach additional raw Virtio block disks (`/dev/vdc`, `/dev/vdd`, …) for databases, Ceph/LVM, or container storage pools.
- **Zero-Config Cloud-Init & SSH** — Automatic `cidata` ISO generation, Ed25519 SSH key provisioning, package installation, and `runcmd` bootstrapping.

---

## 📦 Installation

### From GitHub Releases

Download the latest `darwin-arm64` archive from the [Releases](https://github.com/laileman/voyager/releases) page:

```bash
curl -LO https://github.com/laileman/voyager/releases/latest/download/voyager-v0.1.0-darwin-arm64.tar.gz
tar -xzf voyager-v0.1.0-darwin-arm64.tar.gz
sudo install -m 0755 voyager/voyager voyager/voyager-vz /usr/local/bin/
```

> **Note:** Both `voyager` and `voyager-vz` must reside in the same directory and retain their `com.apple.security.virtualization` and `com.apple.vm.networking` entitlements.

### Build from Source

Requires **macOS 13+** on Apple Silicon (`arm64`) and **Go 1.22+**:

```bash
git clone git@github.com:laileman/voyager.git
cd voyager
make build
./bin/voyager version
```

---

## 🚀 Quick Start

### 1. Inspect Built-in Cloud Image Templates

```bash
./bin/voyager images
```

| Alias | Distro | Release | Arch | Description |
| :--- | :--- | :--- | :--- | :--- |
| `debian:bookworm` | Debian | Bookworm (12) | `arm64` | Debian 12 Official ARM64 Cloud Image |
| `debian:trixie` | Debian | Trixie (13) | `arm64` | Debian 13 Official ARM64 Cloud Image |
| `ubuntu:24.04` | Ubuntu | Noble (24.04 LTS) | `arm64` | Ubuntu 24.04 LTS ARM64 Cloud Image |
| `ubuntu:22.04` | Ubuntu | Jammy (22.04 LTS) | `arm64` | Ubuntu 22.04 LTS ARM64 Cloud Image |
| `alpine:3.20` | Alpine | 3.20 | `arm64` | Alpine Linux 3.20 UEFI Cloud-Init ARM64 |

### 2. Create & Boot a Virtual Machine

```bash
./bin/voyager create -f examples/full.yaml
```

Voyager downloads and caches the base image, clones a sparse APFS root disk, attaches extra block devices, builds the Cloud-Init seed ISO, boots the VM in the background, and sets up any configured Unix socket bridges.

### 3. Manage & Connect

```bash
# List all VMs and their live status / IP / network
./bin/voyager list

# Open an interactive SSH session (or run a command directly)
./bin/voyager ssh full-debian
./bin/voyager ssh full-debian "uname -a && lsblk"

# Stop, start, or delete a VM
./bin/voyager stop full-debian
./bin/voyager start full-debian
./bin/voyager delete full-debian
```

---

## 📄 Declarative VM Manifest (`examples/full.yaml`)

```yaml
name: full-debian
image: debian:bookworm
cpus: 2
memory: 2GiB
disk: 20GiB

# 1. Extra raw Virtio block disks (attached unformatted as /dev/vdc, /dev/vdd, ...)
disks:
  - name: data1
    size: 1GiB
  - name: data2
    size: 2GiB

# 2. Layer-2 network reference (static IP or "dhcp")
network:
  name: default
  ip: 192.168.64.160

# 3. VirtioFS host-to-guest directory mounts
mounts:
  - host: ~/voyager-shared
    guest: /mnt/voyager
    writable: true

# 4. SSH login user & port
ssh:
  user: voyager
  port: 22

# 5. Unix domain socket bridging (Guest -> macOS Host)
sockets:
  - name: echo
    remote: /var/run/voyager-test.sock
    local: ~/.voyager/sockets/full-debian/voyager-test.sock

# 6. Cloud-Init provisioning
cloud_init:
  hostname: full-debian
  packages:
    - curl
    - htop
  runcmd:
    - echo "hello-from-full-debian" > /mnt/voyager/guest-check.txt
```

Validate any manifest before creating a VM:

```bash
./bin/voyager validate -f examples/full.yaml
```

---

## 🌐 Layer-2 Networking (`voyager net`)

Voyager uses macOS `vmnet` in `VMNET_SHARED_MODE` to create real L2 bridge interfaces (`bridge100`, `bridge101`, …) on the host with NAT to the internet.

```bash
# Reconcile network definitions from a YAML file
./bin/voyager net apply -f examples/net.yaml

# List all L2 networks, bridges, subnets, and attached VM counts
./bin/voyager net list

# Inspect a network in detail
./bin/voyager net get default
```

Example `examples/net.yaml`:

```yaml
networks:
  - name: default
    mode: shared-l2
    subnet: 192.168.64.0/24
    gateway: 192.168.64.1
    bridge: bridge100
    range_from: 192.168.64.10
    range_to: 192.168.64.199
```

### Direct Host-to-Container Routing (`examples/docker.yaml`)

With `examples/docker.yaml`, Voyager provisions a Docker Engine VM (`192.168.64.13`) and bridges `/var/run/docker.sock` directly to `~/.voyager/sockets/docker/docker.sock` on macOS:

```bash
# 1. Create the Docker VM
./bin/voyager create -f examples/docker.yaml

# 2. Point your macOS Docker CLI to the bridged socket
export DOCKER_HOST="unix://$HOME/.voyager/sockets/docker/docker.sock"

# 3. Route the container subnet (172.30.0.0/16) through the VM's L2 IP on macOS
sudo route -n add -net 172.30.0.0/16 192.168.64.13
```

Because `examples/docker.yaml` enables `"allow-direct-routing": true` in `/etc/docker/daemon.json` and `gateway_mode_ipv4=nat-unprotected` on the bridge network, your Mac can `ping` and connect to container IPs (`172.30.1.x`) directly without port mapping.

---

## 🔌 Unix Socket Forwarding (`voyager socket`)

Manage guest-to-host Unix socket tunnels dynamically on any running VM:

```bash
# List active socket forwards
./bin/voyager socket list docker

# Add a new Unix socket forward at runtime
./bin/voyager socket add docker \
  --name containerd \
  --remote /run/containerd/containerd.sock \
  --local ~/.voyager/sockets/docker/containerd.sock

# Remove a socket forward
./bin/voyager socket rm docker containerd
```

All configured socket forwards are persisted per VM and automatically re-established when you run `voyager start <vm>`.

---

## 🛠️ CLI Reference

| Command | Description |
| :--- | :--- |
| `voyager create -f <file.yaml>` | Create and start a VM from a YAML configuration |
| `voyager list [--json]` | List all VMs with status, IP, network, CPU, memory, and disk |
| `voyager start <name>` | Start a stopped VM and restore its Unix socket forwards |
| `voyager stop <name>` | Gracefully stop a running VM |
| `voyager delete <name>` | Delete a VM, its disks, and its socket forwards |
| `voyager ssh <name> [cmd...]` | SSH into a VM or execute a remote command |
| `voyager socket <list\|add\|rm>` | Manage Guest-to-Host Unix domain socket bridges |
| `voyager net <apply\|list\|get\|rm>` | Manage shared Layer-2 `vmnet` networks |
| `voyager images [--json]` | List built-in ARM64 Linux cloud image templates |
| `voyager kernel <list\|pull>` | List and pull public ARM64 Linux kernels for custom VM boot |
| `voyager validate -f <file.yaml>` | Validate a VM YAML manifest |
| `voyager version [--json]` | Show version, commit hash, build timestamp, and platform |

---

## 🗂️ Runtime Directory Layout (`~/.voyager`)

```text
~/.voyager/
├── bin/
│   └── voyager-vz              # Staged & codesigned Virtualization.framework helper
├── cache/
│   └── images/                 # Downloaded & converted raw base cloud images
├── networks/
│   └── default.json            # Persisted L2 network definitions
├── sockets/
│   └── <vm-name>/              # Bridged Unix domain sockets on the macOS host
├── ssh/
│   ├── id_ed25519              # Auto-generated SSH private key
│   └── id_ed25519.pub          # Auto-generated SSH public key
└── vms/
    └── <vm-name>/
        ├── state.json          # VM metadata, MAC/IP, PID, and config snapshot
        ├── root.raw            # APFS clonefile copy-on-write root disk
        ├── <extra>.raw         # Additional raw block storage disks
        ├── seed.iso            # NoCloud cidata ISO (meta-data, user-data, network-config)
        ├── efi_nvram.bin       # UEFI variable store
        ├── console.log         # Virtio serial console output
        └── daemon.log          # Hypervisor supervisor log
```

---

## 📄 License

Released under the [MIT License](https://opensource.org/licenses/MIT).
