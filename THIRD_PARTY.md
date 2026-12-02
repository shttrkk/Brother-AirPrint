# Third-party components

The MIT license at the repository root applies to the project's own code and
documentation, not to the printing stack or its dependencies.

| Component | Role | License / source of license information |
|---|---|---|
| OpenPrinting/goipp v1.2.0 | Go IPP encoding and decoding | BSD-2-Clause; see the dependency's LICENSE |
| CUPS 2.2.6 | External print scheduler | Consult COPYING/LICENSE in that exact historical release; do not infer its license from current CUPS |
| cups-filters 1.17.9 | External filters | Consult COPYING and per-file notices in that release |
| brlaser v6 | External Brother raster driver | GPL-2.0-or-later; see upstream COPYING and source headers |
| Avahi 0.6.32 | External DNS-SD advertiser | Consult upstream LICENSE and per-file notices |
| D-Bus, p910nd, Ghostscript, Entware packages | External runtime components | Their respective upstream/package licenses apply |

No CUPS, brlaser, Avahi, firmware, vendor driver or full Entware binary package
is redistributed here. `go mod download` obtains goipp separately, with its
license. If you distribute compiled executables or packaged third-party
drivers, include the required notices and fulfill the applicable source-code
and redistribution obligations.

AirPrint, Bonjour, iPhone and iPad are Apple trademarks. Brother and ASUS names
identify tested equipment. No affiliation, endorsement or certification is
implied.
