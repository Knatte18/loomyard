// config.go holds fabric's configuration: the Config type, its layered-load spec and LoadConfig.

package fabricengine

import (
	"fmt"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/secretpath"
	"gopkg.in/yaml.v3"
)

// ExcludeListKey is fabric.yaml's key holding the warp exclude list.
const ExcludeListKey = "warp_exclude"

// SecretPathsKey is fabric.yaml's key holding the secret-file patterns a hub adds to the ones lym ships.
const SecretPathsKey = "secret_paths"

// PushIntervalKey is fabric.yaml's key holding the seconds between two pushes of one branch.
const PushIntervalKey = "push_interval_s"

// PushCeilingKey is fabric.yaml's key holding the most seconds the interval of a refused or otherwise owed push grows to.
// It is also the longest a driven run waits before it re-steps a network failure.
const PushCeilingKey = "push_ceiling_s"

// PushNoticeAfterKey is fabric.yaml's key holding the minutes a push stays owed before a notice reports it.
const PushNoticeAfterKey = "push_notice_after_min"

// PushMaxAgeKey is fabric.yaml's key holding the minutes owed work waits for a milestone before it is pushed anyway.
const PushMaxAgeKey = "push_max_age_min"

// ArchiveTagRetentionKey is fabric.yaml's key holding the days a local archive tag is kept.
const ArchiveTagRetentionKey = "archive_tag_retention_days"

// OriginArchiveTagRetentionKey is fabric.yaml's key holding the days the records store's archive tags are kept on origin.
const OriginArchiveTagRetentionKey = "origin_archive_tag_retention_days"

// Config holds the keys of fabric.yaml.
type Config struct {
	BranchPrefix                  string `yaml:"branch_prefix"`
	Pathspec                      string `yaml:"pathspec"`
	WarpExclude                   string `yaml:"warp_exclude"`
	SecretPaths                   string `yaml:"secret_paths"`
	PushIntervalS                 int    `yaml:"push_interval_s"`
	PushCeilingS                  int    `yaml:"push_ceiling_s"`
	PushNoticeAfterMin            int    `yaml:"push_notice_after_min"`
	PushMaxAgeMin                 int    `yaml:"push_max_age_min"`
	ArchiveTagRetentionDays       int    `yaml:"archive_tag_retention_days"`
	OriginArchiveTagRetentionDays int    `yaml:"origin_archive_tag_retention_days"`
	BoltSquash                    bool   `yaml:"bolt_squash"`
}

// maxArchiveTagRetentionDays keeps a large configured retention from overflowing time.Duration.
const maxArchiveTagRetentionDays = 100 * 365

// ArchiveTagRetention returns how long a local archive tag is kept before housekeeping deletes it.
// It is never under a day nor over a hundred years of 365 days.
func (c Config) ArchiveTagRetention() time.Duration {
	days := min(max(c.ArchiveTagRetentionDays, 1), maxArchiveTagRetentionDays)
	return time.Duration(days) * 24 * time.Hour
}

// OriginArchiveTagRetention returns how long the records store's archive tags are kept on origin.
// on reports whether that expiry runs at all.
// A value below one day, the shipped zero included, turns it off; one over a hundred years of 365 days is lowered to it.
func (c Config) OriginArchiveTagRetention() (retention time.Duration, on bool) {
	if c.OriginArchiveTagRetentionDays < 1 {
		return 0, false
	}
	days := min(c.OriginArchiveTagRetentionDays, maxArchiveTagRetentionDays)
	return time.Duration(days) * 24 * time.Hour, true
}

// PushTiming is how often lym pushes and retries.
type PushTiming struct {
	// Interval is the least time between two pushes of one branch.
	Interval time.Duration
	// Ceiling is the most the interval of a refused or otherwise owed push grows to, never shorter than Interval.
	// It is also the longest a driven run waits before it re-steps a network failure.
	Ceiling time.Duration
	// NoticeAfter is how long a push stays owed before a notice reports it.
	NoticeAfter time.Duration
	// MaxAge is how long owed work waits for a milestone of its hub before it is pushed anyway.
	MaxAge time.Duration
}

// PushTiming returns the configured push timing, with no value below one second and Ceiling at least Interval.
// The second result holds one warning line for each value it raised, naming the key.
func (c Config) PushTiming() (PushTiming, []string) {
	var warnings []string
	floored := func(key string, value int, unit time.Duration) time.Duration {
		d := time.Duration(value) * unit
		if d >= time.Second {
			return d
		}
		warnings = append(warnings, fmt.Sprintf("%s is %d, below one second; using 1s", configengine.KeyName("fabric", key), value))
		return time.Second
	}
	timing := PushTiming{
		Interval:    floored(PushIntervalKey, c.PushIntervalS, time.Second),
		Ceiling:     floored(PushCeilingKey, c.PushCeilingS, time.Second),
		NoticeAfter: floored(PushNoticeAfterKey, c.PushNoticeAfterMin, time.Minute),
		MaxAge:      floored(PushMaxAgeKey, c.PushMaxAgeMin, time.Minute),
	}
	if timing.Ceiling < timing.Interval {
		warnings = append(warnings, fmt.Sprintf("%s is %s, below %s; using %s",
			configengine.KeyName("fabric", PushCeilingKey), timing.Ceiling, configengine.KeyName("fabric", PushIntervalKey), timing.Interval))
		timing.Ceiling = timing.Interval
	}
	return timing, warnings
}

// SecretPathMatcher returns the matcher over lym's shipped secret-file patterns and the ones SecretPaths adds.
// A malformed added pattern is an error wrapping configengine.ErrInvalid that names the key.
func (c Config) SecretPathMatcher() (secretpath.Matcher, error) {
	m, err := secretpath.New(strings.Fields(c.SecretPaths))
	if err != nil {
		return secretpath.Matcher{}, fmt.Errorf("%w: fabric.yaml's %s: %w", configengine.ErrInvalid, SecretPathsKey, err)
	}
	return m, nil
}

// LoadSecretPathMatcher loads fabric configuration under dirs and returns its SecretPathMatcher.
// It serves a module that refuses a secret file in commits fabric does not make.
func LoadSecretPathMatcher(dirs configengine.Dirs) (secretpath.Matcher, error) {
	cfg, err := LoadConfig(dirs)
	if err != nil {
		return secretpath.Matcher{}, err
	}
	return cfg.SecretPathMatcher()
}

// Dirs returns the pathspec as a slice of directory names, split on whitespace.
func (c Config) Dirs() []string {
	return strings.Fields(c.Pathspec)
}

// WarpExcludePaths returns the warp exclude list as paths relative to a warp worktree's anchor, split on whitespace.
func (c Config) WarpExcludePaths() []string {
	return strings.Fields(c.WarpExclude)
}

// ConfigSpec returns fabric's layered-load spec.
// The pathspec, the warp exclude list, the secret-file key and the board squash switch reach every worktree of the hub.
// So does the origin archive tag retention.
// Every pair therefore converges to one value of each.
// The branch prefix, the push timing and the local archive tag retention are machine conventions,
// so a machine's override may set them over the hub file.
// No key may be set in the local layer.
func ConfigSpec() configengine.Spec {
	return configengine.Spec{
		Name:     "fabric",
		Template: []byte(ConfigTemplate()),
		HubWide:  true,
		Categories: map[string]configengine.Category{
			"branch_prefix":              configengine.CategoryMachine,
			"pathspec":                   configengine.CategoryCrossPair,
			ExcludeListKey:               configengine.CategoryCrossPair,
			SecretPathsKey:               configengine.CategoryGuard,
			PushIntervalKey:              configengine.CategoryMachine,
			PushCeilingKey:               configengine.CategoryMachine,
			PushNoticeAfterKey:           configengine.CategoryMachine,
			PushMaxAgeKey:                configengine.CategoryMachine,
			ArchiveTagRetentionKey:       configengine.CategoryMachine,
			OriginArchiveTagRetentionKey: configengine.CategoryCrossPair,
			BoltSquashKey:                configengine.CategoryCrossPair,
		},
	}
}

// LoadConfig loads and unmarshals fabric configuration strictly through the hub-wide layer stack under dirs.
// It returns an error if the hub is not initialized, that is, if there is no _lym/ directory.
func LoadConfig(dirs configengine.Dirs) (Config, error) {
	resolved, err := configengine.Load(dirs, ConfigSpec())
	if err != nil {
		if strings.Contains(err.Error(), "not initialized") {
			return Config{}, fmt.Errorf("not initialized here; run \"lym fabric reconcile\"; a session lym refuses the verb from reports status: FAILED and the orch runs it")
		}
		return Config{}, err
	}

	var cfg Config
	if err := yaml.Unmarshal(resolved, &cfg); err != nil {
		return Config{}, fmt.Errorf("unmarshal fabric config: %w", err)
	}

	return cfg, nil
}
