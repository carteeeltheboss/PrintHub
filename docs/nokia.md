# Build and deploy on a Nokia G-2426G-A

This guide recreates the tested EcoNet EN7528 Nokia with Linux 3.18.21 and an HP LaserJet 1018. Build everything on a separate Linux machine. The router runs the static server and encoder, and the browser renders PDFs. Use hardware you administer and a trusted LAN.

## 1. Confirm the target

Use an existing authorized OpenSSH login with permission to manage files on /flash and start services. The deployment script reuses a control socket, by default ~/.ssh/nokia.sock. Set up connection sharing with OpenSSH ControlMaster and ControlPath. Use your regular authenticated login to establish the master session.

Connect and power on the printer. On the Nokia, run the following checks.

~~~sh
uname -a
df -k /flash /tmp
ls -l /dev/lp0
grep '^usblp ' /proc/modules
dmesg | grep -iE '03f0|4117|usblp' | tail -10
~~~

The tested device exposes USB 03f0:4117 through usblp as /dev/lp0. BusyBox and uClibc ELF headers decoded as 32-bit little-endian MIPS32r2, O32, with flags 0x70001007. PrintHub uses linux/mipsle, GOMIPS=softfloat, and CGO_ENABLED=0. The C encoder links statically against musl. [Go platform requirements](https://go.dev/wiki/MinimumRequirements)

The control script uses BusyBox start-stop-daemon and runs as UID 65534, GID 99, with nice level 10. The printer device needs to be accessible to that account. The tested firmware exposed /dev/lp0 with mode 0666.

## 2. Build the bundle

The build was tested on x86-64 Ubuntu under WSL 2 with Go 1.26.8 and GCC 11.2.1. Install Go 1.22 or newer, Node.js/npm, git, OpenSSL, curl, Python 3, an OpenSSH client, and standard Linux utilities on the build host.

~~~sh
mkdir -p "$HOME/printhub-build"
cd "$HOME/printhub-build"
git clone https://github.com/OpenPrinting/foo2zjs.git foo2zjs
git -C foo2zjs checkout --detach 80499ed5bf6caa2963ad337e37cfda78a80aab1e

curl --fail --location --output mipsel-musl.tgz \
  https://musl.cc/mipsel-linux-muslsf-cross.tgz
printf '%s  %s\n' \
  a61c3bbf9fbb0be80fe2abdb4ea8b6f5afdf664b5b4104a3784a326270905216 \
  mipsel-musl.tgz | sha256sum -c -
tar -xzf mipsel-musl.tgz

git clone https://github.com/carteeeltheboss/PrintHub.git "$HOME/printhub"
cd "$HOME/printhub"
export FOO2ZJS_SRC="$HOME/printhub-build/foo2zjs"
export MIPSEL_CC="$HOME/printhub-build/mipsel-linux-muslsf-cross/bin/mipsel-linux-muslsf-gcc"
scripts/build-nokia.sh bin/nokia
file bin/nokia/printhub bin/nokia/foo2zjs
~~~

The build pins PDF.js 6.5.438 and checks the npm archive SHA-512 digest. PDFJS_TARBALL can point to a cached copy of that exact archive. The bundle contains both binaries, PDF.js browser assets, and dependency notices. [PDF.js package](https://www.npmjs.com/package/pdfjs-dist/v/6.5.438) · [Pinned encoder source](https://github.com/OpenPrinting/foo2zjs/tree/80499ed5bf6caa2963ad337e37cfda78a80aab1e)

## 3. Configure the LAN address and deploy

The start script binds 192.168.1.254:8088 and accepts clients in 192.168.1.0/24. If your LAN differs, edit the PRINTHUB_ADDR and PRINTHUB_LAN exports in scripts/nokia-control.sh. NOKIA_HOST and NOKIA_USER choose the SSH target.

Keep your authenticated master session open. To start one on the build host, run the following in a separate terminal, substituting your authorized account and IP.

~~~sh
mkdir -p ~/.ssh
ssh -M -S ~/.ssh/nokia.sock ONTUSER@192.168.1.254
~~~

Use the 129,143-byte sihp1018.dl from your existing printer setup. The firmware is proprietary and stays out of Git. On the tested WSL host it was at /var/lib/foo2zjs/firmware/sihp1018.dl. From the PrintHub checkout on the build host, run the deployment.

~~~sh
NOKIA_FIRMWARE=/var/lib/foo2zjs/firmware/sihp1018.dl \
  NOKIA_HOST=192.168.1.254 NOKIA_USER=ONTUSER \
  scripts/deploy-nokia.sh bin/nokia

curl -fsS http://192.168.1.254:8088/api/status
~~~

The script stages the release on /flash, runs both binaries to check compatibility, and starts the service. It keeps the operator's firmware and history during upgrades. Set NOKIA_SOCKET if your master uses a different socket.

Open <http://192.168.1.254:8088> from the same LAN. PrintHub checks the client subnet and accepts the configured IP or the name in PRINTHUB_HOST_ALIAS, each with port 8088. Everyone on that subnet can see job names and submit prints. Leave port forwarding to this service disabled.

For http://printer.lan:8088, add printer.lan with IPv4 address 192.168.1.254 in the Nokia's Network → DNS screen. The service script sets that name as its allowed alias. Clients must use the LAN DNS resolver. Port 8088 keeps PrintHub separate from the GPON portal on port 80.

The same service exposes a [native IPP queue](native-printing.md) for phones and laptops.

## 4. Verify the printer and cold start

1. Confirm the HP1018 shows Connected. Upload a one-page PDF and verify the sheet in the tray.
2. Try a two-page PDF with two copies. For duplex, select the binding edge, inspect and reload the fronts, then press Continue. Check the sheet order and both sides.
3. Open Job history and check the filename, settings, and outcome. Restart the service and verify that history persists.
4. Leave the Nokia running. Turn the printer off for 15 seconds and turn it back on. Wait for Connected, then submit a one-page PDF. PrintHub detects the missing firmware version, uploads the firmware, waits five seconds, and checks printer readiness before sending the page.

The tray check confirms physical output. A finished job reports successful transfer to the USB device. Both native IPP and browser jobs share the firmware check. See [native printing and power-cycle recovery](native-printing.md#power-cycle-recovery).

## 5. Operate, upgrade, or roll back

Run these commands on the router over SSH.

~~~sh
/flash/printhub/nokia-control.sh status
/flash/printhub/nokia-control.sh stop
/flash/printhub/nokia-control.sh start

# Switch to the previous release if one is available
/flash/printhub/nokia-control.sh rollback
~~~

For an upgrade, wait for the queue to become idle, build and deploy again, then verify a test job and the saved history. The selected release is /flash/printhub/current and the rollback target is /flash/printhub/previous. Releases and history survive a router reboot. The verified boot hook lives in RAM-backed /etc/rcS.d, so reconnect after reboot and run the start command. Deployment leaves GPON services, the firewall, the bootloader, and boot configuration intact.

| Path | Purpose |
| --- | --- |
| /flash/printhub/releases/ | Versioned application and browser assets |
| /flash/printhub/state/history.json | Persistent job metadata and settings |
| /flash/printhub/sihp1018.dl | The operator's printer firmware |
| /tmp/printhub-nokia-spool | Temporary compressed page rasters |
| /tmp/printhub-nokia.log | Volatile service log |

The control script's uninstall command with the --purge flag removes PrintHub, its local firmware copy, and job history after stopping the service.

## Troubleshooting

| Symptom | Check |
| --- | --- |
| Printer disconnected | Look for 03f0:4117 in dmesg, verify power, and check /dev/lp0 |
| Firmware or readiness error | Check the firmware file, device permissions, paper and lights, and recent usblp messages |
| Rendering is slow | Choose Fast first. Increase detail for fine text or graphics |
| Browser cannot reach the app | Check the LAN IP, client subnet, service status, and /tmp/printhub-nokia.log |
| Router restarted and the app is offline | Reconnect and run the service start command |
