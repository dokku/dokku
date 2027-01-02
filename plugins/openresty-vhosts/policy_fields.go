package openrestyvhosts

import (
	"fmt"
	"slices"

	"github.com/dokku/nginx-config-validator/policy"
)

// appFieldRules are the rules that use the per-app fields dokku fills in, and the list options it adds its values to
var appFieldRules = map[string][]string{
	"listen-socket-option":       {},
	"reserved-name":              {"prefixes", "allowed"},
	"server-name-not-allowed":    {},
	"shared-variable-definition": {},
}

// mergeAppFields fills the per-app fields of the built-in preset into a policy file: the app's server names, the
// listen addresses and ports every app shares, the reserved names and the variable prefix. Values are added to those the
// policy file already lists. When the preset allows any listen port, a policy file that lists ports keeps them, with the
// host ports of the app's port mappings added. The rules that use these fields get the preset's action unless the policy
// file sets one, so a rule the policy file turns off stays off.
func mergeAppFields(p *policy.Policy, preset *policy.Policy, mappedPorts []int) {
	if preset.Domains != nil {
		domains := policy.Domains{}
		if p.Domains != nil {
			domains = *p.Domains
		}
		domains.Allow = unionStrings(domains.Allow, preset.Domains.Allow)
		p.Domains = &domains
	}

	if preset.Listen != nil {
		listen := policy.Listen{}
		if p.Listen != nil {
			listen = *p.Listen
		}
		listen.Ports = unionInts(listen.Ports, preset.Listen.Ports)
		if len(preset.Listen.Ports) == 0 && len(listen.Ports) > 0 {
			listen.Ports = unionInts(listen.Ports, mappedPorts)
		}
		listen.Addresses = unionStrings(listen.Addresses, preset.Listen.Addresses)
		listen.TLSPorts = unionInts(listen.TLSPorts, preset.Listen.TLSPorts)
		listen.H2CPorts = unionInts(listen.H2CPorts, preset.Listen.H2CPorts)
		p.Listen = &listen
	}

	if p.Rules == nil {
		p.Rules = map[string]policy.RuleConfig{}
	}
	for id, listOptions := range appFieldRules {
		presetConfig, ok := preset.Rules[id]
		if !ok {
			continue
		}
		config := p.Rules[id]
		if config.Action == "" {
			config.Action = presetConfig.Action
		}
		options := map[string]any{}
		for name, value := range config.Options {
			options[name] = value
		}
		for name, value := range presetConfig.Options {
			if slices.Contains(listOptions, name) {
				options[name] = unionAny(options[name], value)
				continue
			}
			options[name] = value
		}
		config.Options = options
		p.Rules[id] = config
	}
}

// unionStrings returns the values of both lists, without repeats, keeping their order
func unionStrings(first []string, second []string) []string {
	result := []string{}
	for _, value := range append(append([]string{}, first...), second...) {
		if !slices.Contains(result, value) {
			result = append(result, value)
		}
	}
	return result
}

// unionInts returns the values of both lists, without repeats, in ascending order
func unionInts(first []int, second []int) []int {
	result := append(append([]int{}, first...), second...)
	slices.Sort(result)
	return slices.Compact(result)
}

// unionAny returns the values of two list options, without repeats, keeping their order
func unionAny(first any, second any) []any {
	result := []any{}
	for _, list := range []any{first, second} {
		values, _ := list.([]any)
		for _, value := range values {
			text := fmt.Sprint(value)
			if !slices.ContainsFunc(result, func(existing any) bool { return fmt.Sprint(existing) == text }) {
				result = append(result, value)
			}
		}
	}
	return result
}
