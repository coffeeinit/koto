// Package config holds the host settings in config.json and the kernel and registry lookups.
package config

import (
	"os"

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
	var c HostConfig
	_ = util.ReadJSON(state.StatePath("config.json"), &c)
	return c
}

// SaveHostConfig writes config.json.
func SaveHostConfig(c HostConfig) error {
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
