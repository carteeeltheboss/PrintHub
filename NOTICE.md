# License notices

Publication of the PrintHub source does not grant an open-source license.

Go, CUPS, Poppler (which supplies pdfinfo), and foo2zjs are separate projects. Their respective licenses apply when you obtain or redistribute them.

HP firmware is proprietary and must be obtained separately. HP and LaserJet are trademarks of their respective owner.

The optional Nokia build packages Mozilla PDF.js 6.5.438 from npm. See its Apache-2.0 license and the accompanying licenses in the bundled font, CMap and WebAssembly directories.

The optional Nokia build compiles the separate OpenPrinting foo2zjs program and its JBIG sources from the caller's checkout. Its source revision and notices accompany the binary. See the upstream source headers for the applicable GPL terms. PrintHub launches this encoder as a separate process.

The native IPP and discovery code uses OpenPrinting goipp (BSD 2-Clause), miekg/dns (BSD 3-Clause), and Go's x/net and x/sys packages (BSD 3-Clause). The Nokia build copies their license texts to the bundle.
