package n8nimport

import (
	"encoding/json"
	"net/url"
	"regexp"
	"strings"
	"unicode"

	"github.com/google/uuid"

	automationdom "github.com/Paca-AI/api/internal/domain/automation"
	bundledom "github.com/Paca-AI/api/internal/domain/configbundle"
)

// removedSecret stands in for a secret in the path of a URL, which cannot be
// left empty.
const removedSecret = "REMOVED"

// headerCredentials are the n8n credentials that only add a request header,
// which can be typed into the call_api node again. Others, such as OAuth2, make
// n8n obtain or sign something for each request.
var headerCredentials = map[string]bool{"httpHeaderAuth": true, "httpBasicAuth": true, "httpBearerAuth": true}

func (n *sourceNode) httpRequest() {
	method := n.params.text("method", "GET")
	switch method {
	case "GET", "POST", "PUT", "PATCH", "DELETE":
	default:
		n.unsupported("the method %s is not supported", method)
	}
	config := automationdom.ActionConfig{Method: method, Headers: make(map[string]string)}
	n.credential(&config)
	n.headers(&config)
	n.body(&config)
	config.URL = n.requestURL()
	n.params.object("options")
	if len(config.Headers) == 0 {
		config.Headers = nil
	}
	n.become(automationdom.KindAction, string(automationdom.ActionCallAPI), config)
	n.warn("it sends a request to another server; review its address and content before activation")
}

func (n *sourceNode) credential(config *automationdom.ActionConfig) {
	switch authentication := n.params.text("authentication", "none"); authentication {
	case "none":
	case "genericCredentialType":
		name := n.params.text("genericAuthType", "")
		if !headerCredentials[name] {
			n.unsupported("the credential type %q is not supported", name)
			return
		}
		if name == "httpHeaderAuth" {
			n.secret("request header of its credential")
			return
		}
		config.Headers["Authorization"] = ""
		n.secret("header Authorization")
	default:
		n.params.take("nodeCredentialType")
		n.unsupported("a predefined credential type is not supported")
	}
}

func (n *sourceNode) headers(config *automationdom.ActionConfig) {
	for _, h := range n.keypairs("sendHeaders", "specifyHeaders", "headerParameters") {
		if config.Headers[h.name] = h.value; h.secret() || isCookie(h.name) {
			config.Headers[h.name] = ""
			n.secret("header " + h.name)
		}
	}
}

func (n *sourceNode) body(config *automationdom.ActionConfig) {
	if !n.params.flag("sendBody") {
		// n8n keeps the parameters of a section that was switched off.
		for _, key := range []string{"contentType", "specifyBody", "bodyParameters", "jsonBody", "body", "rawContentType", "inputDataFieldName"} {
			n.params.take(key)
		}
		return
	}
	contentType := ""
	switch kind := n.params.text("contentType", "json"); kind {
	case "json":
		contentType = "application/json"
		var value any
		if n.params.text("specifyBody", "keypair") == "json" {
			text := n.params.fixedText("jsonBody")
			if text == "" {
				break
			}
			decoded, err := bundledom.DecodeStrictJSON([]byte(text))
			if err != nil {
				n.unsupported("parameter \"jsonBody\" is not valid JSON")
				break
			}
			value = decoded
		} else {
			fields := make(map[string]any)
			for _, p := range n.pairs("bodyParameters") {
				fields[p.name] = p.value
			}
			value = fields
		}
		data, err := json.Marshal(n.withoutSecrets(value, "body"))
		if err != nil {
			n.unsupported("its body cannot be stored")
		}
		config.Body = string(data)
	case "form-urlencoded":
		contentType = "application/x-www-form-urlencoded"
		if n.params.text("specifyBody", "keypair") != "keypair" {
			n.unsupported("a form body must be given as fields")
			break
		}
		form := make(url.Values)
		for _, p := range n.pairs("bodyParameters") {
			if p.secret() {
				p.value = ""
				n.secret("body field " + p.name)
			}
			form.Add(p.name, p.value)
		}
		config.Body = form.Encode()
	case "raw":
		contentType = n.params.text("rawContentType", "")
		config.Body = n.rawBody(n.params.fixedText("body"))
	default:
		n.unsupported("a %s body is not supported", kind)
	}
	for name := range config.Headers {
		if strings.EqualFold(name, "Content-Type") {
			return
		}
	}
	if contentType != "" {
		config.Headers["Content-Type"] = contentType
	}
}

// requestURL returns the address with its query parameters. A URL is stored and
// shown as plain text in Paca, so no credential may stay in it.
func (n *sourceNode) requestURL() string {
	text := n.params.fixedText("url")
	query := n.keypairs("sendQuery", "specifyQuery", "queryParameters")
	if text == "" {
		n.unsupported("it has no fixed URL")
		return ""
	}
	u, err := url.Parse(text)
	// The error is not shown: it repeats the URL.
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		n.unsupported("its URL is not a valid http or https address")
		return ""
	}
	if u.User != nil {
		u.User = nil
		n.secret("user name and password of the URL")
	}
	segments := strings.Split(u.EscapedPath(), "/")
	for i, segment := range segments {
		if looksSecret(segment) {
			segments[i] = removedSecret
			n.secret("URL path")
		}
	}
	if u.Path, err = url.PathUnescape(strings.Join(segments, "/")); err != nil {
		n.unsupported("its URL is not a valid http or https address")
		return ""
	}
	u.RawPath = strings.Join(segments, "/")
	u.Fragment, u.RawFragment = "", ""

	var parts []string
	for part := range strings.SplitSeq(u.RawQuery, "&") {
		name, value, _ := strings.Cut(part, "=")
		plainName, nameErr := url.QueryUnescape(name)
		plainValue, valueErr := url.QueryUnescape(value)
		if nameErr != nil || valueErr != nil {
			n.unsupported("the query of its URL is malformed")
			return ""
		}
		switch {
		case part == "":
		case (pair{name: plainName, value: plainValue}).secret():
			parts = append(parts, name+"=")
			n.secret("query parameter " + plainName)
		default:
			parts = append(parts, part)
		}
	}
	for _, q := range query {
		if q.secret() {
			q.value = ""
			n.secret("query parameter " + q.name)
		}
		parts = append(parts, url.QueryEscape(q.name)+"="+url.QueryEscape(q.value))
	}
	u.RawQuery = strings.Join(parts, "&")
	return u.String()
}

// rawBody blanks the secrets of a JSON body, and all of any other body that
// seems to hold one.
func (n *sourceNode) rawBody(text string) string {
	if value, err := bundledom.DecodeStrictJSON([]byte(text)); err == nil {
		if data, err := json.Marshal(n.withoutSecrets(value, "body")); err == nil {
			return string(data)
		}
	}
	if looksSecret(text) || assignedSecret.MatchString(text) {
		n.secret("body")
		return ""
	}
	return text
}

type pair struct{ name, value string }

func (p pair) secret() bool {
	return p.value != "" && (isSecretName(p.name) || looksSecret(p.value))
}

// keypairs reads an optional section of name and value fields.
func (n *sourceNode) keypairs(enabled, specify, key string) []pair {
	on := n.params.flag(enabled)
	mode := n.params.text(specify, "keypair")
	if !on {
		n.params.take(key)
		n.params.take(strings.Replace(specify, "specify", "json", 1))
		return nil
	}
	if mode != "keypair" {
		n.unsupported("parameter %q must use fields, not JSON", specify)
		return nil
	}
	return n.pairs(key)
}

func (n *sourceNode) pairs(key string) []pair {
	var pairs []pair
	for _, p := range n.params.object(key).objects("parameters") {
		entry := pair{name: p.fixedText("name"), value: p.fixedText("value")}
		if entry.name != "" {
			pairs = append(pairs, entry)
		} else if entry.value != "" {
			n.unsupported("a field of %q has no name", key)
		}
	}
	return pairs
}

// withoutSecrets returns a JSON value with its secrets blanked.
func (n *sourceNode) withoutSecrets(value any, path string) any {
	switch x := value.(type) {
	case map[string]any:
		for _, key := range sortedKeys(x) {
			if isSecretName(key) && !isBlank(x[key]) {
				x[key] = ""
				n.secret(path + "." + key)
				continue
			}
			x[key] = n.withoutSecrets(x[key], path+"."+key)
		}
	case []any:
		for i := range x {
			x[i] = n.withoutSecrets(x[i], path)
		}
	case string:
		if looksSecret(x) {
			n.secret(path)
			return ""
		}
	}
	return value
}

func isCookie(header string) bool {
	return strings.EqualFold(header, "Cookie")
}

// secretNames are common names of credentials that IsSensitiveName, which
// matches endings, does not cover.
var secretNames = map[string]bool{
	"key": true, "auth": true, "pwd": true, "pass": true, "sig": true, "signature": true,
	"xauth": true, "xauthkey": true, "passphrase": true, "jwt": true, "bearer": true, "sessionid": true,
}

func isSecretName(name string) bool {
	plain := strings.ToLower(strings.NewReplacer("_", "", "-", "").Replace(name))
	return bundledom.IsSensitiveName(name) || secretNames[plain]
}

var (
	authScheme  = regexp.MustCompile(`(?i)^\s*(bearer|basic|token|digest|apikey)\s+\S`)
	knownSecret = regexp.MustCompile(`\b(sk-|sk_|pk_live_|rk_|gh[pousr]_|github_pat_|glpat-|xox[a-z]-|AKIA|AIza|eyJ)[\w-]{8,}|-----BEGIN `)
	// assignedSecret matches a credential name followed by a value in free text.
	assignedSecret = regexp.MustCompile(`(?i)(token|secret|password|passwd|credentials?|api[_-]?key|private[_-]?key|access[_-]?key|authorization)["']?\s*[:=>]`)
	longWord       = regexp.MustCompile(`[\w-]{20,}`)
	hexWord        = regexp.MustCompile(`^[0-9a-fA-F]{32,}$`)
)

// looksSecret reports whether a value looks like a credential whatever its name
// is. It may be wrong about a long random identifier; that one then has to be
// entered again, which is better than importing a credential.
func looksSecret(value string) bool {
	if authScheme.MatchString(value) || knownSecret.MatchString(value) {
		return true
	}
	for _, word := range longWord.FindAllString(value, -1) {
		if uuid.Validate(word) == nil {
			continue
		}
		if hexWord.MatchString(word) ||
			strings.ContainsFunc(word, unicode.IsUpper) && strings.ContainsFunc(word, unicode.IsLower) && strings.ContainsFunc(word, unicode.IsDigit) {
			return true
		}
	}
	return false
}
