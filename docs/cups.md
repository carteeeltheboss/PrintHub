# Ubuntu and WSL 2 setup

PrintHub uses an existing Linux CUPS queue. The tested printer was an HP LaserJet 1018 with the foo2zjs driver.

## 1. Prepare CUPS

On Ubuntu, install the client tools and Poppler. If you are creating an HP1018 queue from scratch, install CUPS and the Ubuntu driver package as well. Keep an existing working printer configuration if you already have one.

~~~sh
sudo apt update
sudo apt install cups-client poppler-utils
# For a new HP1018 CUPS setup
sudo apt install cups printer-driver-foo2zjs
~~~

On native Ubuntu, plug the printer into the Linux host. On Windows, use USB passthrough to attach it to WSL 2. Follow the [Microsoft USB passthrough guide](https://learn.microsoft.com/en-us/windows/wsl/connect-usb) for installation and permissions. Typical PowerShell commands are below. Replace BUSID with the value shown by usbipd list. The initial bind requires administrator PowerShell.

~~~powershell
usbipd list
usbipd bind --busid BUSID
usbipd attach --wsl --busid BUSID
~~~

With CUPS running, open <http://localhost:631> from a browser, add the printer, and select the matching driver. For the optional helper documented below, name the queue HP1018. Verify CUPS can print before starting PrintHub.

~~~sh
lpstat -t
lp -d HP1018 /path/to/test.pdf
~~~

## 2. Start PrintHub

Install Go 1.22 or newer on the Linux host. Clone the repository, then run PrintHub as your regular user.

~~~sh
git clone https://github.com/carteeeltheboss/PrintHub.git ~/printhub
cd ~/printhub
bash start.sh
~~~

The startup script uses an executable in bin/printhub-linux-amd64 when available on x86-64. A clean checkout builds from source. Open <http://localhost:8088> and keep the terminal running. Use Ctrl+C to stop the service.

The default bind address is 127.0.0.1:8088. Use PRINTHUB_ADDR=127.0.0.1:8089 if port 8088 is occupied. Keep the service on loopback or a trusted LAN. Anyone who can reach the app can see its job history and submit a job.

## 3. Optional HP1018 firmware helper

Some HP1018 setups need the printer firmware uploaded after power-on. Use your existing compatible firmware file at /var/lib/foo2zjs/firmware/sihp1018.dl. Obtain the file separately from the repository.

The helper in scripts/hp1018-init and its invocation in cups.go match a specific HP1018 USB serial from the tested setup. Compare both with lpstat -v HP1018 and adapt both matches to your own device before installing it. The helper also expects a queue named HP1018 and a 129,143-byte firmware file.

~~~sh
bash start.sh --install-firmware-helper
~~~

The installer creates a root-owned helper and grants your user permission to run that exact helper without arguments. The PrintHub server itself runs as your regular user. To remove the helper, run bash scripts/remove-firmware-helper.sh.

## 4. Use and troubleshoot

- In PrintHub, select a PDF and adjust print options. For manual duplex, follow the reload prompt before pressing Continue.
- If the queue disappears on WSL, check usbipd list on Windows and lpstat -t in Ubuntu. USB passthrough attaches the printer to one host at a time.
- If a standalone CUPS test succeeds and PrintHub rejects the upload, check that pdfinfo is available and run it on the same PDF.
- Job history lives in ~/.config/printhub/history.json when XDG_CONFIG_HOME is unset. If XDG_CONFIG_HOME is set, PrintHub stores it under that directory instead.
