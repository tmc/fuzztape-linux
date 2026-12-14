module github.com/tmc/fuzztape-linux

go 1.26

require (
	github.com/goccy/go-linux v0.1.1
	github.com/tmc/fuzztape v0.5.0
)

require github.com/goccy/linuxwasm2go v0.2.0 // indirect

replace github.com/goccy/go-linux => github.com/tmc/go-linux v0.1.2-0.20261214021235-33515f4594f6
