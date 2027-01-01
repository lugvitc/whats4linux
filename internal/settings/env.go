package settings

import (
	"os"
	"reflect"
	"regexp"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
)

// dotenvKeys are the only keys a .env file in the working directory may
// set: the logging switches. The file is read, never loaded into the
// process environment, so it cannot redirect anything else (APPDIR, which
// picks the tray helper binary, XDG paths, GTK or GLib variables).
var dotenvKeys = map[string]bool{"DEBUG": true, "LOG_LEVEL": true}

// readDotenv reads ./.env (tests replace it).
var readDotenv = func() (map[string]string, error) { return godotenv.Read() }

func (c *_settings) setupEnvVars() {
	file, _ := readDotenv() // a missing or invalid .env is ignored
	applyEnvFrom(c, dotenvLookup(os.LookupEnv, file))
}

// dotenvLookup resolves a key from the process environment first (it wins,
// as with godotenv.Load), then from the .env file for dotenvKeys only.
func dotenvLookup(env func(string) (string, bool), file map[string]string) func(string) (string, bool) {
	return func(key string) (string, bool) {
		if v, ok := env(key); ok {
			return v, true
		}
		if !dotenvKeys[key] {
			return "", false
		}
		v, ok := file[key]
		return v, ok
	}
}

// applyEnv sets the int, string and bool fields of the struct ptr points to
// from environment variables named after them in UPPER_SNAKE_CASE.
func applyEnv(ptr any) { applyEnvFrom(ptr, os.LookupEnv) }

// applyEnvFrom is applyEnv with the variables resolved by lookup.
func applyEnvFrom(ptr any, lookup func(string) (string, bool)) {
	val := reflect.ValueOf(ptr).Elem()
	for i := 0; i < val.NumField(); i++ {
		name := toUpperSnakeCase(val.Type().Field(i).Name)

		envVal, ok := lookup(name)
		if !ok {
			continue
		}

		switch val.Type().Field(i).Type.Kind() {
		case reflect.Int:
			if ev, err := strconv.ParseInt(envVal, 10, 64); err == nil {
				val.Field(i).SetInt(ev)
			}
		case reflect.String:
			val.Field(i).SetString(envVal)
		case reflect.Bool:
			if ev, err := strconv.ParseBool(envVal); err == nil {
				val.Field(i).SetBool(ev)
			}
		}
	}
}

var matchFirstCap = regexp.MustCompile("(.)([A-Z][a-z]+)")
var matchAllCap = regexp.MustCompile("([a-z0-9])([A-Z])")

func toUpperSnakeCase(str string) string {
	snake := matchFirstCap.ReplaceAllString(str, "${1}_${2}")
	snake = matchAllCap.ReplaceAllString(snake, "${1}_${2}")
	return strings.ToUpper(snake)
}
