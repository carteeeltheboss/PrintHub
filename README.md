# PrintHub

PrintHub is a small browser interface for printing PDFs. It supports copies, page ranges, paper size, orientation, toner-saving draft mode, manual duplex, cancellation, and the last 50 job records.

| Setup | Where printing happens | Guide |
| --- | --- | --- |
| Ubuntu or WSL 2 | The Linux host uses its existing CUPS queue | [Ubuntu and WSL setup](docs/cups.md) |
| Nokia G-2426G-A with HP LaserJet 1018 | The browser renders pages and the Nokia sends jobs directly to the USB printer | [Nokia build and deployment](docs/nokia.md) |

For the built-in Print menu on phones and laptops, see [native Wi-Fi printing](docs/native-printing.md).

See [how PrintHub works](docs/architecture.md) for the data flow, print settings, rendering modes, source map, and validation results.

## Quick start with an existing CUPS queue

Run in Ubuntu with Go 1.22 or newer, CUPS client tools, and Poppler's pdfinfo installed.

~~~sh
git clone https://github.com/carteeeltheboss/PrintHub.git ~/printhub
cd ~/printhub
lpstat -t
bash start.sh
~~~

Open <http://127.0.0.1:8088>. On WSL 2, this address works from the Windows browser when WSL localhost forwarding is available.

## Tests and license notices

Run go test -race ./... from the checkout. The [architecture guide](docs/architecture.md#validation) describes what the automated tests cover and what was checked on the Nokia.

See [license notices](NOTICE.md) for PrintHub and its build dependencies.
