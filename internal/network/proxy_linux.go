package network

import (
	"net/http"
	"net/url"
)

// Desktops keep no common proxy setting, so follow HTTPS_PROXY, HTTP_PROXY and NO_PROXY.
func systemProxy(r *http.Request) (*url.URL, error) { return http.ProxyFromEnvironment(r) }
