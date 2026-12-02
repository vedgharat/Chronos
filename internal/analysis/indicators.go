package analysis

import (
	"encoding/json"
	"net/netip"
	"net/url"
	"strings"
)

func checkSGIngress(input configInput) (string, string) {
	rules, ok := input.config["ipPermissions"].([]any)
	if !ok {
		return unknown, "No recognizable ingress permission list was captured."
	}
	complete := true
	for _, item := range rules {
		permission, ok := item.(map[string]any)
		if !ok {
			complete = false
			continue
		}
		use, evaluated := sensitiveProtocolAndPorts(permission)
		if !evaluated {
			complete = false
		}
		if !use {
			continue
		}
		ipv4 := permission["ipv4Ranges"]
		if ipv4 == nil {
			ipv4 = permission["ipRanges"]
		}
		world4, known4 := worldCIDR(ipv4, "cidrIp", true)
		world6, known6 := worldCIDR(permission["ipv6Ranges"], "cidrIpv6", false)
		if world4 || world6 {
			return fail, "An eligible recorded ingress permission contains an unrestricted IPv4 or IPv6 CIDR."
		}
		complete = complete && known4 && known6
	}
	if !complete {
		return unknown, "The capture omits protocol, port, or address-family details needed for the check."
	}
	return pass, "The recorded ingress contains no supported unrestricted sensitive-port configuration."
}

func sensitiveProtocolAndPorts(permission map[string]any) (matches, complete bool) {
	protocol, ok := permission["ipProtocol"].(string)
	if !ok {
		return false, false
	}
	switch strings.ToLower(protocol) {
	case "-1":
		return true, true
	case "tcp", "6":
		from, fromOK := port(permission["fromPort"])
		to, toOK := port(permission["toPort"])
		if !fromOK || !toOK || from > to {
			return false, false
		}
		for _, p := range []int64{22, 1433, 1521, 3306, 3389, 5432, 6379, 27017} {
			if from <= p && p <= to {
				return true, true
			}
		}
		return false, true
	case "udp", "17", "icmp", "1", "icmpv6", "58":
		return false, true
	default:
		return false, false
	}
}

func port(value any) (int64, bool) {
	number, ok := value.(json.Number)
	if !ok {
		return 0, false
	}
	n, err := number.Int64()
	return n, err == nil && n >= 0 && n <= 65535
}

func worldCIDR(value any, field string, ipv4 bool) (world, complete bool) {
	entries, ok := value.([]any)
	if !ok {
		return false, false
	}
	complete = true
	for _, entry := range entries {
		text, ok := entry.(string)
		if !ok {
			text, _ = decodedObject(entry)[field].(string)
		}
		prefix, err := netip.ParsePrefix(text)
		if err != nil || prefix.Addr().Is4() != ipv4 {
			complete = false
			continue
		}
		world = world || prefix.Bits() == 0
	}
	return world, complete
}

func checkIAMWildcard(input configInput) (string, string) {
	doc := policyDocument(input.config)
	statements := list(doc["Statement"])
	if statements == nil {
		return unknown, "No supported identity-policy statement list was captured."
	}
	complete := true
	for _, entry := range statements {
		statement, ok := entry.(map[string]any)
		if !ok {
			complete = false
			continue
		}
		switch statement["Effect"] {
		case "Deny":
			continue
		case "Allow":
		default:
			complete = false
			continue
		}
		actions, resources := stringList(statement["Action"]), stringList(statement["Resource"])
		if len(actions) == 0 || len(resources) == 0 {
			complete = false
			continue
		}
		for _, action := range actions {
			service, name, _ := strings.Cut(action, ":")
			if action == "*" || service != "" && name == "*" {
				return fail, "A recorded Allow statement contains an unrestricted action wildcard."
			}
		}
	}
	if !complete {
		return unknown, "At least one statement uses absent or unsupported policy elements."
	}
	return pass, "The supported statements contain no unrestricted Allow action wildcard."
}

func policyDocument(config map[string]any) map[string]any {
	if direct, ok := config["policyDocument"]; ok {
		return parsePolicy(direct)
	}
	entries, ok := config["policyVersionList"].([]any)
	if !ok {
		return nil
	}
	var document map[string]any
	found := false
	for _, entry := range entries {
		row, _ := entry.(map[string]any)
		if row["isDefaultVersion"] != true {
			continue
		}
		if found {
			return nil
		}
		found, document = true, parsePolicy(row["document"])
	}
	return document
}

func parsePolicy(raw any) map[string]any {
	if parsed := decodedObject(raw); parsed != nil {
		return parsed
	}
	text, ok := raw.(string)
	if !ok {
		return nil
	}
	plain, err := url.PathUnescape(text)
	if err != nil || text == plain {
		return nil
	}
	return decodedObject(plain)
}

func list(value any) []any {
	if items, ok := value.([]any); ok {
		return items
	}
	if item, ok := value.(map[string]any); ok {
		return []any{item}
	}
	return nil
}

func stringList(value any) []string {
	switch items := value.(type) {
	case string:
		if items != "" {
			return []string{items}
		}
	case []any:
		out := make([]string, 0, len(items))
		for _, item := range items {
			text, ok := item.(string)
			if !ok || text == "" {
				return nil
			}
			out = append(out, text)
		}
		return out
	}
	return nil
}
