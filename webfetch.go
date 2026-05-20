// Package webfetch provides a weave tool extension for fetching web content.
package webfetch

import "github.com/weave-agent/weave/sdk"

// FetchConfig holds configuration for the webfetch tool.
type FetchConfig struct {
	Timeout int `json:"timeout" default:"30" env:"TIMEOUT"`
	MaxSize int `json:"max_size" default:"100000" env:"MAX_SIZE"`
}

// Ensure the config type is used, satisfying static analysis.
var _ = sdk.Tool(nil)
