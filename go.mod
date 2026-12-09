module github.com/tmc/fuzztape-linux

go 1.26

// Until fuzztape v0.6.0 is published.
replace github.com/tmc/fuzztape => ../fuzztape

require (
	github.com/goccy/go-linux v0.1.1
	github.com/tmc/fuzztape v0.4.0
)

require github.com/goccy/linuxwasm2go v0.1.0 // indirect
