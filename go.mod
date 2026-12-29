module github.com/lapingvino/devotional-pwa

go 1.26.0

require github.com/phpdave11/gofpdf v1.4.2

require (
	github.com/BurntSushi/toml v1.5.0 // indirect
	github.com/LaPingvino/inqwire v0.12.0 // indirect
	github.com/LaPingvino/tompouce v0.14.0 // indirect
	github.com/disintegration/imaging v1.6.2 // indirect
	github.com/flopp/go-findfont v0.1.0 // indirect
	github.com/fogleman/gg v1.3.0 // indirect
	github.com/fyne-io/oksvg v0.2.1-0.20260918172519-a9af55fa95d9 // indirect
	github.com/go-text/typesetting v0.3.6-0.20261212171048-72a3276dd134 // indirect
	github.com/goccy/go-graphviz v0.2.10 // indirect
	github.com/golang/freetype v0.0.0-20170609003504-e2365dfdc4a0 // indirect
	github.com/srwiley/rasterx v0.0.0-20220730225603-2ab79fcdd4ef // indirect
	github.com/tetratelabs/wazero v1.10.1 // indirect
	github.com/yuin/goldmark v1.8.2 // indirect
	golang.org/x/image v0.46.0 // indirect
	golang.org/x/net v0.50.0 // indirect
	golang.org/x/sys v0.48.0 // indirect
	golang.org/x/text v0.42.0 // indirect
	gopkg.in/yaml.v3 v3.0.1 // indirect
)

require (
	filippo.io/edwards25519 v1.1.0 // indirect
	github.com/LaPingvino/inquire v0.25.1-0.20261229190608-cbe718fd69aa
	github.com/go-sql-driver/mysql v1.9.3
)

replace github.com/phpdave11/gofpdf => ./gofpdf-patch
