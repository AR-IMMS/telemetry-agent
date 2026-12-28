package secrets

import (
	"fmt"
	"os"
	"strings"
	"time"
)

const (
	// EnvSecretProvider selects the ordered comma-separated secret providers.
	// Supported values: env_file, file_dir, vault.
	EnvSecretProvider = "AR_IMMS_SECRET_PROVIDER"

	// EnvSecretDir configures the directory path for FileDirProvider.
	EnvSecretDir = "AR_IMMS_SECRET_DIR"

	// Vault KV v2 configuration environment variables.
	EnvVaultAddr       = "AR_IMMS_VAULT_ADDR"
	EnvVaultSecretPath = "AR_IMMS_VAULT_SECRET_PATH"
	EnvVaultToken      = "AR_IMMS_VAULT_TOKEN"
	EnvVaultTokenFile  = "AR_IMMS_VAULT_TOKEN_FILE"
	EnvVaultNamespace  = "AR_IMMS_VAULT_NAMESPACE"
	EnvVaultCAFile     = "AR_IMMS_VAULT_CA_FILE"
	EnvVaultTTL        = "AR_IMMS_VAULT_TTL"
)

// BuildDefaultProvider builds a ChainProvider based on AR_IMMS_SECRET_PROVIDER
// and related environment variables.
//
// When AR_IMMS_SECRET_PROVIDER is unset:
//   - Always includes env_file (<data_dir>/credentials/collector.env).
//   - Automatically appends file_dir when AR_IMMS_SECRET_DIR is set.
func BuildDefaultProvider(statePath string) (*ChainProvider, error) {
	return BuildProviderFromLookup(statePath, os.Getenv)
}

// BuildProviderFromLookup builds a ChainProvider using a custom env lookup (useful for tests).
func BuildProviderFromLookup(statePath string, getenv func(string) string) (*ChainProvider, error) {
	rawList := strings.TrimSpace(getenv(EnvSecretProvider))
	secretDir := strings.TrimSpace(getenv(EnvSecretDir))

	var names []string
	if rawList == "" {
		names = []string{EnvFileProviderName}
		if secretDir != "" {
			names = append(names, FileDirProviderName)
		}
	} else {
		for _, part := range strings.Split(rawList, ",") {
			name := strings.ToLower(strings.TrimSpace(part))
			if name != "" {
				names = append(names, name)
			}
		}
	}

	providers := make([]Provider, 0, len(names))
	for _, name := range names {
		switch name {
		case EnvFileProviderName:
			providers = append(providers, NewEnvFileProvider(statePath))
		case FileDirProviderName:
			providers = append(providers, NewFileDirProvider(secretDir))
		case VaultKVProviderName:
			var ttl time.Duration
			if rawTTL := strings.TrimSpace(getenv(EnvVaultTTL)); rawTTL != "" {
				parsed, err := time.ParseDuration(rawTTL)
				if err != nil {
					return nil, fmt.Errorf("parse %s: %w", EnvVaultTTL, err)
				}
				ttl = parsed
			}
			vp, err := NewVaultKVProvider(VaultKVConfig{
				Address:    getenv(EnvVaultAddr),
				SecretPath: getenv(EnvVaultSecretPath),
				Token:      getenv(EnvVaultToken),
				TokenFile:  getenv(EnvVaultTokenFile),
				Namespace:  getenv(EnvVaultNamespace),
				CAFile:     getenv(EnvVaultCAFile),
				TTL:        ttl,
			})
			if err != nil {
				return nil, err
			}
			providers = append(providers, vp)
		default:
			return nil, fmt.Errorf("unsupported secret provider %q in %s (expected env_file, file_dir, or vault)", name, EnvSecretProvider)
		}
	}
	return NewChainProvider(providers...), nil
}
