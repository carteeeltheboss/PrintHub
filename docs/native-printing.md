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

The Nokia returned its printer attributes over IPP, completed real Apple Raster and PWG Raster submissions, and sent Wi-Fi discovery responses to a Windows client. A Linux CUPS client successfully added the driverless queue. Phone discovery and Windows printer installation depend on the client and network. Guest Wi-Fi and access points that isolate clients can block discovery.

[Apple AirPrint instructions](https://support.apple.com/en-us/109349) · [Android and Mopria instructions](https://mopria.org/print-from-android)
