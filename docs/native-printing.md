# Print from a phone or laptop

The Nokia build advertises **PrintHub HP LaserJet 1018** over local Wi-Fi. The web interface at port 8088 also serves its IPP print queue. Put the phone or laptop on the same trusted LAN. The Nokia GPON portal continues to use port 80.

| Device | How to add or select PrintHub |
| --- | --- |
| iPhone or iPad | In a document app, tap **Share → Print**, then choose **PrintHub HP LaserJet 1018** |
| Android | Enable the built-in Print Service under **Settings → Printing** if needed, then select PrintHub in the app's Print menu |
| Mac | Add the discovered PrintHub printer in **System Settings → Printers & Scanners** |
| Windows | Use **Settings → Printers & scanners** and choose PrintHub if discovered. For directed discovery on a supported Windows version, use the IPP URL below |
| Linux desktop | Add an IPP Everywhere printer at ipp://192.168.1.254:8088/ipp/print |

The printer's HTTP URL for Windows directed discovery is http://192.168.1.254:8088/ipp/print. In PowerShell with print-management permissions, run the following if you need to add the printer manually. [Microsoft IPP class driver guidance](https://learn.microsoft.com/en-us/universal-print/fundamentals/universal-print-connector-with-ipp)

~~~powershell
Add-Printer -Name 'PrintHub HP LaserJet 1018' -IppURL 'http://192.168.1.254:8088/ipp/print'
~~~

For Linux systems running CUPS, the following adds a driverless queue on the laptop. The Nokia itself still runs PrintHub and foo2zjs.

~~~sh
sudo lpadmin -p PrintHub -E -v ipp://192.168.1.254:8088/ipp/print -m everywhere
~~~

## What native printing supports

- The app announces the queue over multicast DNS, including the AirPrint and IPP Everywhere discovery subtypes.
- The phone or laptop renders pages and sends Apple Raster or PWG Raster over IPP. PrintHub converts those pages to monochrome and uses the same Nokia USB backend and history as browser jobs.
- The native queue supports one-sided printing, copies, and A4, A5, Letter, and Legal. Use the browser interface for manual duplex or to upload a PDF directly.
- Anyone on the allowed LAN can use the queue. Keep the service's ports closed to the internet.

## Power-cycle recovery

| What was restarted | What to do |
| --- | --- |
| HP LaserJet 1018 only | Wait for the printer to reconnect, then print again. The first pass loads the firmware if the printer reports no firmware version, waits five seconds, and checks readiness. Both the native queue and the web interface use this same USB preparation code. |
| PrintHub service only | Reopen the app or refresh the device's printer list. PrintHub announces the queue again and reads its saved history. |
| Nokia router | Reconnect over SSH and run /flash/printhub/nokia-control.sh start. The files, firmware, and history are on flash. The service and its Wi-Fi announcements resume after the manual start. |

If the printer loses power during a job, check the output tray before resubmitting. A retry can print a fresh copy of pages that already reached the tray. See [Nokia operations and rollback](nokia.md#5-operate-upgrade-or-roll-back).

## Check discovery and job delivery

Discovery uses multicast DNS on UDP 5353. The IPP endpoint and the web interface share TCP 8088. If the web interface loads and PrintHub is missing from the printer list, check that both devices are on the same LAN and that the Wi-Fi allows multicast between clients. Add the IPP URL manually on supported laptops to test the queue independently of discovery.

From a Linux client with ipptool and its bundled tests installed, query the printer without sending a job.

~~~sh
ipptool -tv ipp://192.168.1.254:8088/ipp/print /usr/share/cups/ipptool/get-printer-attributes.test
~~~

Check PrintHub's Job history after a native print. Finished means the stream was sent successfully. Check the output tray to confirm the page.

## Validation

The Nokia completed real Apple Raster and PWG Raster submissions and returned Wi-Fi discovery replies to a Windows client. A Linux CUPS client added the driverless queue. Windows queue installation required permissions unavailable to the test session. The owner confirmed that native printing works on their setup.

The HP1018 cold-start test was verified through the web interface. The native queue calls the same firmware and readiness code. A separate native print immediately after a printer power cycle remains unverified. Router reboot still requires a manual service start.

[Apple AirPrint instructions](https://support.apple.com/en-us/109349) · [Android and Mopria instructions](https://mopria.org/print-from-android)
