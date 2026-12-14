module github.com/phmotad/fireguild

go 1.26.0

require (
	github.com/dop251/goja v0.0.0-20261203221755-2444fb574d84
	github.com/evanw/esbuild v0.28.2
	github.com/jackc/pgx/v5 v5.13.0
	github.com/yuin/goldmark v1.8.7
	golang.org/x/crypto v0.60.0
	gopkg.in/yaml.v3 v3.0.1
)

require (
	github.com/dlclark/regexp2/v2 v2.11.0 // indirect
	github.com/go-sourcemap/sourcemap v2.1.3+incompatible // indirect
	github.com/google/jsonschema-go v0.4.3 // indirect
	github.com/google/pprof v0.0.0-20230207041349-798e818bf904 // indirect
	github.com/jackc/pgpassfile v1.0.0 // indirect
	github.com/jackc/pgservicefile v0.0.0-20240606120523-5a60cdf6a761 // indirect
	github.com/jackc/puddle/v2 v2.2.3 // indirect
	github.com/kr/text v0.2.0 // indirect
	github.com/rogpeppe/go-internal v1.16.0 // indirect
	github.com/yosida95/uritemplate/v3 v3.0.2 // indirect
	golang.org/x/sync v0.25.0 // indirect
	golang.org/x/text v0.44.0 // indirect
	golang.org/x/time v0.15.0 // indirect
)

require (
	github.com/modelcontextprotocol/go-sdk v1.9.0
	github.com/segmentio/asm v1.1.3 // indirect
	github.com/segmentio/encoding v0.5.4 // indirect
	golang.org/x/oauth2 v0.35.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
)

// 1.0.0 and 1.1.0 were published before anyone used FireGuild and were
// withdrawn: it is in beta (0.x). v1.1.1 only carries the retraction.
retract [v1.0.0, v1.1.1]
