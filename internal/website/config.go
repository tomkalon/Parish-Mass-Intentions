package website

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"os"
	"strings"

	"go-parafia/internal/safefile"
)

// ConfigName is the file in the data folder with the website login. It stays
// outside the database, so exports and backups never carry the password.
const ConfigName = "strona.json"

const apiPath = "/wp-json/parish/v1"

type Config struct {
	Host     string `json:"host"`
	Login    string `json:"login"`
	Password string `json:"password"`
}

func (c Config) Ready() bool {
	return c.Host != "" && c.Login != "" && c.Password != ""
}

var (
	ErrNoHost      = errors.New("website address is empty")
	ErrInvalidHost = errors.New("website address is not valid")
	ErrInsecure    = errors.New("website address must use https")
)

// BaseURL turns the address typed in the settings into the API base URL.
func BaseURL(host string) (string, error) {
	host = strings.TrimSpace(host)
	if host == "" {
		return "", ErrNoHost
	}
	if !strings.Contains(host, "://") {
		host = "https://" + host
	}

	u, err := url.Parse(host)
	if err != nil || u.Hostname() == "" || u.User != nil {
		return "", ErrInvalidHost
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !isLoopback(u.Hostname()) {
			return "", ErrInsecure
		}
	default:
		return "", ErrInvalidHost
	}

	path := u.Path
	if i := strings.Index(path, "/wp-json"); i >= 0 {
		path = path[:i]
	}
	path = strings.TrimRight(path, "/")

	return u.Scheme + "://" + u.Host + path + apiPath, nil
}

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)

	return ip != nil && ip.IsLoopback()
}

// HostMessage describes a problem with the address for the settings form.
func HostMessage(err error) string {
	switch {
	case errors.Is(err, ErrNoHost):
		return "Wpisz adres strony parafii, np. www.parafia.pl."
	case errors.Is(err, ErrInsecure):
		return "Adres musi zaczynać się od https:// – program wysyła hasło tylko szyfrowanym połączeniem."
	default:
		return "To nie wygląda na adres strony. Wpisz go tak jak w przeglądarce, np. www.parafia.pl."
	}
}

func LoadConfig(path string) (Config, error) {
	var cfg Config
	if path == "" {
		return cfg, nil
	}

	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}

	err = json.Unmarshal(data, &cfg)
	if err != nil {
		return Config{}, fmt.Errorf("reading %s: %w", path, err)
	}

	return cfg, nil
}

func SaveConfig(path string, cfg Config) error {
	if path == "" {
		return errors.New("no data folder for the website settings")
	}
	if cfg == (Config{}) {
		err := os.Remove(path)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}

	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}

	return safefile.Write(path, data, 0o600)
}
