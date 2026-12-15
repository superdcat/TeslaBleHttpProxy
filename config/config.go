package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/charmbracelet/log"
	"github.com/wimaha/TeslaBleHttpProxy/internal/logging"
)

// Legacy key files for backward compatibility (will be removed in future)
var PublicKeyFile = "key/public.pem"
var PrivateKeyFile = "key/private.pem"

// GetActiveKeyFiles returns the private and public key file paths for the active key
func GetActiveKeyFiles() (string, string) {
	// Import here to avoid circular dependency
	activeRole := getActiveKeyRole()
	return getKeyFilesForRole(activeRole)
}

// getActiveKeyRole returns the active key role (internal function to avoid circular dependency)
func getActiveKeyRole() string {
	// Check for active key config file
	if data, err := os.ReadFile("key/active_key.json"); err == nil {
		var config struct {
			Role string `json:"role"`
		}
		if err := json.Unmarshal(data, &config); err == nil && config.Role != "" {
			return config.Role
		}
	}

	// Check for legacy keys (backward compatibility - should be migrated on startup)
	// Only return legacy if owner keys don't exist (migration might be pending)
	if _, err := os.Stat("key/private.pem"); err == nil {
		if _, err := os.Stat("key/owner/private.pem"); err != nil {
			return "" // Empty string indicates legacy keys (migration pending)
		}
		// Owner keys exist, so prefer them
		return "owner"
	}

	// Default to charging_manager if no keys exist (recommended for security)
	return "charging_manager"
}

// getKeyFilesForRole returns key file paths for a given role
// Uses filepath.Join for safe path construction
func getKeyFilesForRole(role string) (string, string) {
	// Support legacy single key format for backward compatibility
	if role == "" {
		// Check if legacy keys exist
		if _, err := os.Stat("key/private.pem"); err == nil {
			// If owner keys exist (migration happened), prefer them
			if _, err := os.Stat("key/owner/private.pem"); err == nil {
				// Owner keys exist, use them instead of legacy
				return "key/owner/private.pem", "key/owner/public.pem"
			}
			return "key/private.pem", "key/public.pem"
		}
		// Default to charging_manager if no legacy keys (recommended for security)
		role = "charging_manager"
	}

	// Validate role contains only safe characters (basic check)
	// Full validation should be done by ValidateRole in control package
	if strings.Contains(role, "..") || strings.Contains(role, "/") || strings.Contains(role, "\\") {
		// Path traversal attempt detected, default to charging_manager
		role = "charging_manager"
	}

	// New role-based key structure - use filepath.Join for safety
	keyDir := filepath.Join("key", role)
	return filepath.Join(keyDir, "private.pem"), filepath.Join(keyDir, "public.pem")
}

// GetKeyFilesForRole returns key file paths for a given role (public function)
func GetKeyFilesForRole(role string) (string, string) {
	return getKeyFilesForRole(role)
}

// Version is set at build time via linker flags
var Version = "*undefined*"

// Flavor identifies the fork in the version and capabilities routes.
const Flavor = "superdcat"

type Config struct {
	LogLevel             string
	HttpListenAddress    string
	ScanTimeout          int      // Seconds to scan for BLE devices
	CacheMaxAge          int      // Seconds for HTTP Cache-Control header max-age (used for body controller state responses). If set to 0, cache headers are disabled.
	VehicleDataCacheTime int      // Seconds to cache VehicleData endpoint responses in memory. Each endpoint is cached separately per VIN.
	APIToken             APIToken // Optional API token (apiToken, UC1007); disabled when empty.

	BTAdapter              string // Bluetooth adapter (btAdapter, UC1021), e.g. hci1; empty: default adapter. Validated by control.SetupAdapter.
	ConnectionTimeout      int    // Seconds the BLE connection stays open (connectionTimeout, UC1021); 29 by default.
	ReleaseAdapterWhenIdle bool   // Give the adapter back to BlueZ while the queue is idle (releaseAdapterWhenIdle, UC1021).

	TrustedOrigins []string // Origins (scheme://host[:port]) allowed to send state-changing requests from a browser, e.g. a reverse proxy that rewrites the Host header (trustedOrigins, wimaha 2.5.0).
}

var AppConfig *Config

// apiTokenRecommendation is logged at startup when apiToken is not set at all (UC1018).
const apiTokenRecommendation = "apiToken is not set: anyone who can reach the proxy can send commands and read the vehicle data, location (location_data) and charging and preconditioning schedules (charge_schedule_data, preconditioning_schedule_data) included; setting apiToken is recommended unless a client cannot send it (evcc tesla-ble)"

// maxLoggedEnvValue bounds the characters of an environment value written to the logs.
const maxLoggedEnvValue = 64

// quoteEnvValue returns v quoted (%q) and cut to maxLoggedEnvValue characters, for the logs.
func quoteEnvValue(v string) string {
	q := fmt.Sprintf("%q", v)
	if r := []rune(q); len(r) > maxLoggedEnvValue {
		return string(r[:maxLoggedEnvValue])
	}
	return q
}

func LoadConfig() *Config {
	envLogLevel := os.Getenv("logLevel")
	if envLogLevel == "debug" {
		logging.SetLevel(log.DebugLevel)
		logging.Debug("LogLevel set to debug")
	}
	if envLogLevel == "" {
		envLogLevel = "info"
	}

	addr := os.Getenv("httpListenAddress")
	if addr == "" {
		addr = ":8080"
	}
	logging.Info("Env:", "httpListenAddress", addr)

	cacheMaxAge := os.Getenv("cacheMaxAge")
	if cacheMaxAge == "" {
		cacheMaxAge = "5" // default value
	}
	cacheMaxAgeInt, err := strconv.Atoi(cacheMaxAge)
	if err != nil {
		logging.Error("Invalid cacheMaxAge value, using default (5)", "error", err)
		cacheMaxAgeInt = 5
	}
	logging.Info("Env:", "cacheMaxAge", cacheMaxAgeInt)

	scanTimeout := os.Getenv("scanTimeout")
	if scanTimeout == "" {
		scanTimeout = "5" // default value
	}
	scanTimeoutInt, err := strconv.Atoi(scanTimeout)
	if err != nil {
		logging.Error("Invalid scanTimeout value, using default (5)", "error", err)
		scanTimeoutInt = 5
	}
	logging.Info("Env:", "scanTimeout", scanTimeoutInt)

	vehicleDataCacheTime := os.Getenv("vehicleDataCacheTime")
	if vehicleDataCacheTime == "" {
		vehicleDataCacheTime = "30" // default value: 30 seconds
	}
	vehicleDataCacheTimeInt, err := strconv.Atoi(vehicleDataCacheTime)
	if err != nil {
		logging.Error("Invalid vehicleDataCacheTime value, using default (30)", "error", err)
		vehicleDataCacheTimeInt = 30
	}
	logging.Info("Env:", "vehicleDataCacheTime", vehicleDataCacheTimeInt)

	rawAPIToken := os.Getenv("apiToken")
	apiToken := NewAPIToken(rawAPIToken)
	logging.Info("Env:", "apiToken", apiToken.String())
	switch {
	case rawAPIToken == "":
		logging.Info(apiTokenRecommendation)
	case !apiToken.Enabled():
		logging.Warn("apiToken is blank: authentication stays disabled")
	}

	// Adapter options (UC1021): logged only when set, so a proxy without them logs as before.
	// Raw values never go to the logs as they are: quoted and truncated (quoteEnvValue).
	btAdapter := strings.TrimSpace(os.Getenv("btAdapter"))
	if btAdapter != "" {
		logging.Info("Env:", "btAdapter", quoteEnvValue(btAdapter))
	}

	rawConnectionTimeout := os.Getenv("connectionTimeout")
	connectionTimeout, err := ParseConnectionTimeout(rawConnectionTimeout)
	if err != nil {
		logging.Warn(fmt.Sprintf("Invalid connectionTimeout value, using default (%d)", DefaultConnectionTimeout), "value", quoteEnvValue(rawConnectionTimeout), "error", err)
	}
	if strings.TrimSpace(rawConnectionTimeout) != "" {
		logging.Info("Env:", "connectionTimeout", connectionTimeout)
	}

	rawRelease := os.Getenv("releaseAdapterWhenIdle")
	releaseAdapterWhenIdle, err := ParseReleaseAdapterWhenIdle(rawRelease)
	if err != nil {
		logging.Warn("Invalid releaseAdapterWhenIdle value, adapter release stays disabled", "value", quoteEnvValue(rawRelease), "error", err)
	}
	if strings.TrimSpace(rawRelease) != "" {
		logging.Info("Env:", "releaseAdapterWhenIdle", releaseAdapterWhenIdle)
	}

	var trustedOrigins []string
	for _, origin := range strings.Split(os.Getenv("trustedOrigins"), ",") {
		if origin = strings.TrimSpace(origin); origin != "" {
			trustedOrigins = append(trustedOrigins, origin)
		}
	}
	if len(trustedOrigins) > 0 {
		logging.Info("Env:", "trustedOrigins", trustedOrigins)
	}

	return &Config{
		LogLevel:             envLogLevel,
		HttpListenAddress:    addr,
		CacheMaxAge:          cacheMaxAgeInt,
		ScanTimeout:          scanTimeoutInt,
		VehicleDataCacheTime: vehicleDataCacheTimeInt,
		APIToken:             apiToken,
		TrustedOrigins:       trustedOrigins,

		BTAdapter:              btAdapter,
		ConnectionTimeout:      connectionTimeout,
		ReleaseAdapterWhenIdle: releaseAdapterWhenIdle,
	}
}

func InitConfig() {
	AppConfig = LoadConfig()
}
