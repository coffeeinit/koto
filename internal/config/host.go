// Package config holds the host settings in config.json and the kernel and registry lookups.
package config

import (
	"os"
	"strings"

	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

// HostConfig is the content of config.json under the state folder.
type HostConfig struct {
	Kernel   string `json:"Kernel,omitempty"`
	Registry string `json:"Registry,omitempty"`
	Profile  string `json:"Profile,omitempty"`
	LogLevel string `json:"LogLevel,omitempty"`
}

// LoadHostConfig reads config.json. A missing file gives zero values.
func LoadHostConfig() HostConfig {
	c, _ := LoadHostConfigE()
	return c
}

// LoadHostConfigE is LoadHostConfig with the error surfaced: a
// corrupt config.json must not silently drop Kernel/Registry/
// Profile/LogLevel. A missing file is not an error.
func LoadHostConfigE() (HostConfig, error) {
	var c HostConfig
	path := state.StatePath("config.json")
	if _, err := os.Stat(path); err != nil {
		return c, nil
	}
	if err := util.ReadJSON(path, &c); err != nil {
		return c, err
	}
	return c, nil
}

// ValidLogLevels are the accepted config.json LogLevel values
// (Firecracker logger spelling).
var ValidLogLevels = []string{"Error", "Warning", "Info", "Debug", "Trace", "Off"}

// LogLevel returns the configured log level: KOTO_LOG_LEVEL wins,
// then config.json LogLevel, then "Info". Invalid values fall back
// to "Info" (SaveHostConfig rejects them at write time).
func LogLevel() string {
	for _, v := range []string{os.Getenv("KOTO_LOG_LEVEL"), LoadHostConfig().LogLevel} {
		for _, l := range ValidLogLevels {
			if strings.EqualFold(v, l) {
				return l
			}
		}
	}
	return "Info"
}

// SaveHostConfig writes config.json. A set LogLevel must be valid.
func SaveHostConfig(c HostConfig) error {
	if c.LogLevel != "" {
		ok := false
		for _, l := range ValidLogLevels {
			if strings.EqualFold(c.LogLevel, l) {
				c.LogLevel, ok = l, true
			}
		}
		if !ok {
			return &os.PathError{Op: "save config.json: invalid LogLevel (want Error|Warning|Info|Debug|Trace|Off)", Path: c.LogLevel}
		}
	}
	return util.WriteJSON(state.StatePath("config.json"), &c)
}

// KernelPath returns the guest kernel to use.
// KOTO_KERNEL wins, then config.json, then the installed default kernel.
func KernelPath() string {
	if k := os.Getenv("KOTO_KERNEL"); k != "" {
		return k
	}

	if c := LoadHostConfig(); c.Kernel != "" {
		return c.Kernel
	}

	defaultKernel := state.StatePath("kernels", "default", "vmlinux")
	if _, err := os.Stat(defaultKernel); err == nil {
		return defaultKernel
	}

	return state.StatePath("vmlinux")
}

// DefaultRegistry returns the registry host. KOTO_REGISTRY wins over config.json.
func DefaultRegistry() string {
	if r := os.Getenv("KOTO_REGISTRY"); r != "" {
		return r
	}
	return LoadHostConfig().Registry
}
