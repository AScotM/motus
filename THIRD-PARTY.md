# Third-party notices

Motus application source code is GPL-3.0-only.

The release bundles these unmodified browser library distributions:

- Bootstrap 5.3.8, MIT. https://github.com/twbs/bootstrap
  License: web/assets/vendor/bootstrap/LICENSE.
- Leaflet 1.9.4, BSD 2-Clause. https://github.com/Leaflet/Leaflet
  License: web/assets/vendor/leaflet/LICENSE. Bundled Leaflet CSS image assets
  are from the same distribution.

These files retain their original terms. No remote browser map tiles, map
images, fonts or third-party tracking code are included.

Go dependencies, including the pure-Go SQLite driver, are fetched as pinned
in go.mod and go.sum, and are not vendored in this source release. Consult their
respective upstream source licenses.

The actual Vilnius data provider is SĮ Susisiekimo paslaugos (JUDU):
https://judu.lt/atviri-duomenys/. Provider data is not redistributed in the source
release, and is subject to the separately published provider data terms.
