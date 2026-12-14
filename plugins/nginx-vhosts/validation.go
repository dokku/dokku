package nginxvhosts

import "github.com/dokku/dokku/plugins/common"

// ValidatePropertyValue checks that a value is acceptable for the given nginx property.
// An empty value is always accepted, as it unsets the property.
func ValidatePropertyValue(key string, value string) error {
	return common.ValidateNginxPropertyValue(key, value)
}
