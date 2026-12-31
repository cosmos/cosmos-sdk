package config

import (
	"github.com/spf13/viper"
)

// ValidateConfigFile reads the app config file at path on top of the SDK
// defaults and checks it with [Config.ValidateBasic].
//
// It only reads: the file is never created, changed or removed, and neither
// environment variables nor CLI flags can slip into the result. Handy for CI
// that wants to look at a config before installing it.
func ValidateConfigFile(path string) error {
	v := viper.New()
	v.SetConfigFile(path)
	v.SetConfigType("toml")
	if err := v.ReadInConfig(); err != nil {
		return err
	}

	conf, err := GetConfig(v)
	if err != nil {
		return err
	}

	return conf.ValidateBasic()
}
