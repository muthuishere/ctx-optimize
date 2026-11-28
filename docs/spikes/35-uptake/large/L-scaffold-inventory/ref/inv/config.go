package inv

// Config configures a server.
type Config struct {
	// MaxItems caps the number of stored items; <= 0 means unlimited.
	MaxItems int
}

func (c Config) limited() bool { return c.MaxItems > 0 }
