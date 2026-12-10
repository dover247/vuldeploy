package cli

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"os"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/dover247/vuldeploy/internal/catalog"
	"github.com/dover247/vuldeploy/internal/config"
	"github.com/dover247/vuldeploy/internal/lab"
)

// rangeSpec is the desired state of a range (vuldeploy apply).
type rangeSpec struct {
	Environments []string
	Network      string
	Egress       *bool
	Memory       string
}

func loadRangeFile(path string) (*rangeSpec, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, lab.Errorf("%s: no such file", path)
	} else if err != nil {
		return nil, err
	}
	var raw map[string]any
	if _, err := toml.Decode(string(data), &raw); err != nil {
		return nil, lab.Errorf("%s: %v", path, err)
	}
	section, ok := raw["range"].(map[string]any)
	if !ok {
		return nil, lab.Errorf("%s: missing [range] table", path)
	}
	var unknown []string
	for k := range section {
		switch k {
		case "network", "egress", "memory", "environments":
		default:
			unknown = append(unknown, k)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return nil, lab.Errorf("%s: unknown key(s) in [range]: %s", path, strings.Join(unknown, ", "))
	}
	spec := &rangeSpec{}
	if v, ok := section["environments"]; ok {
		list, ok := v.([]any)
		if !ok {
			return nil, lab.Errorf("%s: 'environments' must be a list of IDs or names", path)
		}
		seen := map[string]bool{}
		for _, item := range list {
			var s string
			switch x := item.(type) {
			case string:
				s = x
			case int64:
				s = fmt.Sprint(x)
			default:
				return nil, lab.Errorf("%s: 'environments' must be a list of IDs or names", path)
			}
			if !seen[s] {
				seen[s] = true
				spec.Environments = append(spec.Environments, s)
			}
		}
	}
	if v, ok := section["network"]; ok {
		s, ok := v.(string)
		if !ok {
			return nil, lab.Errorf("%s: 'network' must be a string", path)
		}
		spec.Network = s
	}
	if v, ok := section["egress"]; ok {
		b, ok := v.(bool)
		if !ok {
			return nil, lab.Errorf("%s: 'egress' must be true or false", path)
		}
		spec.Egress = &b
	}
	if v, ok := section["memory"]; ok {
		s, ok := v.(string)
		if !ok || !config.ValidMemory(s) {
			return nil, lab.Errorf("%s: 'memory' must look like '512m' or '2g'", path)
		}
		spec.Memory = s
	}
	return spec, nil
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func shuffleEnvs(s []*catalog.Environment) {
	for i := len(s) - 1; i > 0; i-- {
		j, _ := rand.Int(rand.Reader, big.NewInt(int64(i+1)))
		s[i], s[j.Int64()] = s[j.Int64()], s[i]
	}
}
