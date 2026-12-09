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
