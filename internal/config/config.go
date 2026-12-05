package config

var CONFIG Config

type Config struct {
	Network  string      `mapstructure:"defaultNetwork"`
	Password string      `mapstructure:"defaultPassword"`
	Prefix   string      `mapstructure:"prefix"`
	Services []V1Service `mapstructure:"services"`

	// Dir is the directory containing the loaded config file. Relative compose
	// paths resolve against it. Set by the CLI after loading; not read from YAML.
	Dir string `mapstructure:"-"`
}

type V1Service struct {
	Name              string `mapstructure:"name"`
	OutputName        string `mapstructure:"outputName"`
	Version           string `mapstructure:"defaultVersion"`
	HasPassword       bool   `mapstructure:"hasPassword"`
	CustomPassword    string `mapstructure:"customPassword"`
	Compose           string `mapstructure:"compose"`
	Docker            Docker `mapstructure:"docker"`
	HasCliConnect     bool   `mapstructure:"hasCliConnect"`
	CliConnectCommand string `mapstructure:"cliConnectCommand"`
	HasWebConnect     bool   `mapstructure:"hasWebConnect"`
	WebConnectUrl     string `mapstructure:"webConnectUrl"`
	// ConnectionString is an optional template for the DSN/URL apps use to
	// reach the service, e.g. postgresql://postgres:{{.PASSWORD}}@{{.HOST}}:{{port 5432}}.
	// Shown by create, show and url.
	ConnectionString string `mapstructure:"connectionString"`
}

// IsComposeService returns true if the service is configured with a compose file
func (s *V1Service) IsComposeService() bool {
	return s.Compose != ""
}

// ResolvePassword returns the password to use for this service, in order of
// precedence: the CLI --password flag, the service's customPassword, then the
// global defaultPassword.
func (s *V1Service) ResolvePassword(cliPassword, defaultPassword string) string {
	if cliPassword != "" {
		return cliPassword
	}
	if s.CustomPassword != "" {
		return s.CustomPassword
	}
	return defaultPassword
}

type Docker struct {
	ImageName                 string        `mapstructure:"imageName"`
	PortMappings              []PortMapping `mapstructure:"portMappings"`
	IsPersistent              bool          `mapstructure:"isPersistent"`
	Volumes                   []Volume      `mapstructure:"volumes"`
	EnvVars                   []string      `mapstructure:"envVars"`
	AdditionalDockerArguments []string      `mapstructure:"additionalDockerArguments"`
	CustomAppCommands         []string      `mapstructure:"customAppCommands"`
}

type PortMapping struct {
	// HostIP optionally restricts the published port to one host interface
	// (e.g. 127.0.0.1). Empty means all interfaces.
	HostIP    string `mapstructure:"hostIp"`
	Host      int    `mapstructure:"host"`
	Container int    `mapstructure:"container"`
}

type Volume struct {
	Source  string `mapstructure:"source"`
	Target  string `mapstructure:"target"`
	IsNamed bool   `mapstructure:"isNamed"`
	// Options are docker mount options appended as a third segment, e.g. "ro" or "ro,z".
	Options string `mapstructure:"options"`
}

func (c *Config) GetServiceByName(name string) *V1Service {
	for i := range c.Services {
		if c.Services[i].Name == name {
			return &c.Services[i]
		}
	}

	return nil
}

func (c *Config) GetAllServiceNames() []string {
	var names []string
	for _, service := range c.Services {
		names = append(names, service.Name)
	}

	return names
}

func (c *Config) ServiceExists(name string) bool {
	for _, service := range c.Services {
		if service.Name == name {
			return true
		}
	}

	return false
}
