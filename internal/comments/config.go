package comments

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"

	"go.yaml.in/yaml/v3"
)

type visibility string

const (
	alwaysShow visibility = "always-show"
	neverShow  visibility = "never-show"
)

type rule struct {
	Directory string     `yaml:"directory"`
	Global    visibility `yaml:"global"`
	pattern   *regexp.Regexp
}

type config struct {
	Workers int    `yaml:"workers"`
	Rules   []rule `yaml:"rules"`
}

func readConfig(root string, global bool) (config, error) {
	name := filepath.Join(root, ".go-comments.yml")
	file, err := os.Open(name)
	if errors.Is(err, os.ErrNotExist) {
		return config{Workers: defaultWorkers}, nil
	}
	if err != nil {
		return config{}, err
	}
	defer file.Close()

	cfg := config{Workers: defaultWorkers}
	decoder := yaml.NewDecoder(file)
	decoder.KnownFields(true)
	if err := decoder.Decode(&cfg); err != nil && err != io.EOF {
		return config{}, fmt.Errorf("%s: %w", name, err)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return config{}, fmt.Errorf("%s: expected one YAML document", name)
	}
	if cfg.Workers < 1 || cfg.Workers > maxWorkers {
		return config{}, fmt.Errorf("%s: workers must be between 1 and %d", name, maxWorkers)
	}
	if !global {
		cfg.Rules = nil
	}
	for i := range cfg.Rules {
		rule := &cfg.Rules[i]
		if rule.Global != alwaysShow && rule.Global != neverShow {
			return config{}, fmt.Errorf("%s: rule %d needs global: always-show or never-show", name, i+1)
		}
		pattern, err := regexp.Compile(rule.Directory)
		if rule.Directory == "" {
			return config{}, fmt.Errorf("%s: rule %d needs a directory regex", name, i+1)
		}
		if err != nil {
			return config{}, fmt.Errorf("%s: directory regex in rule %d: %w", name, i+1, err)
		}
		rule.pattern = pattern
	}
	return cfg, nil
}

func (cfg config) visibility(dir string) visibility {
	for _, rule := range cfg.Rules {
		if rule.pattern.MatchString(dir) {
			return rule.Global
		}
	}
	return ""
}
