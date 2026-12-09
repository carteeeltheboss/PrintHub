# PrintHub

PrintHub is a small browser interface for an existing CUPS printer queue on Ubuntu or Ubuntu under WSL 2. It serves plain HTML and JavaScript from a Go executable.

## Setup

You need Go 1.22 or newer, a working CUPS queue, and pdfinfo from poppler-utils. For the HP LaserJet 1018, attach the printer to Ubuntu first. On WSL 2, use USB passthrough with usbipd-win. Verify the queue with lpstat -t.

Clone and run these commands inside Ubuntu:

    git clone https://github.com/carteeeltheboss/PrintHub.git ~/printhub
    cd ~/printhub
    bash start.sh

The startup script builds from source if the local Linux executable is missing. Open http://localhost:8088 in your browser and leave the terminal running.

### Optional HP1018 firmware helper

The helper assumes a CUPS queue named HP1018, USB serial KP1G7B9, and existing firmware at /var/lib/foo2zjs/firmware/sihp1018.dl. Review scripts/hp1018-init and scripts/install-firmware-helper.sh before running this command:

    bash start.sh --install-firmware-helper

Setup installs a root-owned helper and a sudoers rule for that helper without arguments. The web app runs as your regular user. Remove the helper with bash scripts/remove-firmware-helper.sh.

## Printing

The page shows USB connection status for the HP1018, CUPS queue status, and active jobs. Upload a PDF and choose copies, sides, page range, paper, orientation, quality, resolution, and fit. For manual duplex, follow the paper-reload instructions and press Continue for each copy.

Job history keeps the last 50 finished, failed, or cancelled PrintHub jobs and their settings in ~/.config/printhub/history.json. PrintHub deletes uploaded PDFs after processing. A finished job has completed its CUPS pass.

PrintHub listens on 127.0.0.1:8088 by default. Set PRINTHUB_ADDR to use a different address or port. Anyone who can reach the service can submit a job, so keep it on your computer or trusted LAN.

## Tests and builds

Run go test -race ./... from the project directory. To build for another Linux architecture, set GOARCH to the target architecture and run bash scripts/build-linux.sh. The build script produces the Go application. The target needs its own supported printing stack. The current backend uses CUPS and has been exercised on Ubuntu WSL 2.

See [license notices](NOTICE.md).

## Nokia G-2426G-A

This backend uses the Nokia's /dev/lp0 device with the HP LaserJet 1018 (03f0:4117). It checks IEEE 1284 firmware and printer status before each pass, loading the user's firmware when the version is absent. The browser rasterizes locally using bundled PDF.js; the Nokia receives gzip-compressed monochrome rasters and encodes them with static foo2zjs. The Nokia needs BusyBox and its existing USB printer driver.

Fast rendering is the Nokia default. It renders each PDF page once at 120 dpi and scales the monochrome bitmap to the selected printer resolution. More settings offers Balanced (up to 300 dpi) and Full detail for native-resolution rendering. That mode uses the original lower-memory strip renderer and can take longer on image-heavy PDFs.

The Nokia service binds to 192.168.1.254:8088 and accepts clients on 192.168.1.0/24. The LAN page is open without a password. It accepts one job at a time, limits PDF input to 20 MiB and compressed raster uploads to 24 MiB, and writes up to 50 terminal job records to /flash/printhub/state/history.json. Job data lives in /tmp and is cleaned after a job, or on the next service start after a crash.

Build on a separate Linux machine with Go, npm, OpenSSL, and a MIPS32r2 little-endian soft-float musl cross compiler. Set FOO2ZJS_SRC to the OpenPrinting source checkout, and MIPSEL_CC to that compiler. The build pins PDF.js and checks its archive digest.

~~~sh
scripts/build-nokia.sh bin/nokia
NOKIA_FIRMWARE=/var/lib/foo2zjs/firmware/sihp1018.dl scripts/deploy-nokia.sh bin/nokia
~~~

Deployment uses the active ~/.ssh/nokia.sock connection by default. The firmware comes from the operator's own WSL installation and stays outside source control. NOKIA_SOCKET, NOKIA_USER, and NOKIA_HOST configure the SSH connection. The router service address itself is specific to this deployment.

On the router, run /flash/printhub/nokia-control.sh with start, stop, or status. The rollback command switches to the previous release when available. Use uninstall --purge to stop the service and remove the application, job history, and its temporary directory.

The service files and job history persist in /flash. This firmware executes its startup scripts from volatile /etc/rcS.d and has no verified persistent application startup hook. After a router reboot, reconnect by SSH and run /flash/printhub/nokia-control.sh start. The deployment leaves the router's boot configuration untouched.
