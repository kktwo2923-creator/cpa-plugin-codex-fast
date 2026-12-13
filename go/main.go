package main

/*
#include <stdint.h>
#include <stdlib.h>

typedef struct {
	void* ptr;
	size_t len;
} cliproxy_buffer;

typedef struct {
	uint32_t abi_version;
	void* host_ctx;
	void* call;
	void* free_buffer;
} cliproxy_host_api;

typedef int (*cliproxy_plugin_call_fn)(char*, uint8_t*, size_t, cliproxy_buffer*);
typedef void (*cliproxy_plugin_free_fn)(void*, size_t);
typedef void (*cliproxy_plugin_shutdown_fn)(void);

typedef struct {
	uint32_t abi_version;
	cliproxy_plugin_call_fn call;
	cliproxy_plugin_free_fn free_buffer;
	cliproxy_plugin_shutdown_fn shutdown;
} cliproxy_plugin_api;

extern int cliproxyPluginCall(char*, uint8_t*, size_t, cliproxy_buffer*);
extern void cliproxyPluginFree(void*, size_t);
extern void cliproxyPluginShutdown(void);
*/
import "C"

import (
	"strings"
	"sync/atomic"
	"unsafe"

	"github.com/MoeForge/moego/json"
	"github.com/MoeForge/moego/ojson"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
	"gopkg.in/yaml.v3"
)

// Defaults: a client-facing FAST alias that is rewritten to the plain model and
// tagged with the priority service tier before it reaches the Codex upstream.
const (
	defaultModel       = "gpt-6.3-astra-fast"
	defaultTarget      = "gpt-6.3-astra"
	defaultServiceTier = "priority"
	pluginVersion      = "0.2.0"
)

var (
	enabled     atomic.Bool
	fastModel   atomic.Value // string
	targetModel atomic.Value // string
	serviceTier atomic.Value // string
)

type envelope struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *envelopeError  `json:"error,omitempty"`
}

type envelopeError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type lifecycleRequest struct {
	ConfigYAML []byte `json:"config_yaml"`
}

type pluginConfig struct {
	Enabled     *bool  `yaml:"enabled"`
	Model       string `yaml:"model"`
	Target      string `yaml:"target"`
	ServiceTier string `yaml:"service_tier"`
}

type registrationCapability struct {
	RequestNormalizer  bool `json:"request_normalizer"`
	RequestInterceptor bool `json:"request_interceptor"`
}

type registration struct {
	SchemaVersion uint32                 `json:"schema_version"`
	Metadata      pluginapi.Metadata     `json:"metadata"`
	Capabilities  registrationCapability `json:"capabilities"`
}

func main() {}

//export cliproxy_plugin_init
func cliproxy_plugin_init(_ *C.cliproxy_host_api, plugin *C.cliproxy_plugin_api) C.int {
	if plugin == nil {
		return 1
	}
	plugin.abi_version = C.uint32_t(pluginabi.ABIVersion)
	plugin.call = C.cliproxy_plugin_call_fn(C.cliproxyPluginCall)
	plugin.free_buffer = C.cliproxy_plugin_free_fn(C.cliproxyPluginFree)
	plugin.shutdown = C.cliproxy_plugin_shutdown_fn(C.cliproxyPluginShutdown)
	return 0
}

//export cliproxyPluginCall
func cliproxyPluginCall(method *C.char, request *C.uint8_t, requestLen C.size_t, response *C.cliproxy_buffer) C.int {
	if response != nil {
		response.ptr = nil
		response.len = 0
	}
	if method == nil {
		writeResponse(response, errorEnvelope("invalid_method", "method is required"))
		return 1
	}
	var requestBytes []byte
	if request != nil && requestLen > 0 {
		requestBytes = C.GoBytes(unsafe.Pointer(request), C.int(requestLen))
	}
	raw, errHandle := handleMethod(C.GoString(method), requestBytes)
	if errHandle != nil {
		writeResponse(response, errorEnvelope("plugin_error", errHandle.Error()))
		return 1
	}
	writeResponse(response, raw)
	return 0
}

//export cliproxyPluginFree
func cliproxyPluginFree(ptr unsafe.Pointer, len C.size_t) {
	if ptr != nil {
		C.free(ptr)
	}
}

//export cliproxyPluginShutdown
func cliproxyPluginShutdown() {}

func handleMethod(method string, request []byte) ([]byte, error) {
	switch method {
	case pluginabi.MethodPluginRegister, pluginabi.MethodPluginReconfigure:
		if errConfigure := configure(request); errConfigure != nil {
			return nil, errConfigure
		}
		return okEnvelope(pluginRegistration())
	case pluginabi.MethodRequestNormalize:
		return normalizeRequest(request)
	case pluginabi.MethodRequestInterceptBefore, pluginabi.MethodRequestInterceptAfter:
		return interceptRequest(request)
	default:
		return errorEnvelope("unknown_method", "unknown method: "+method), nil
	}
}

func currentModel() string {
	if v, ok := fastModel.Load().(string); ok && v != "" {
		return v
	}
	return defaultModel
}

func currentTarget() string {
	if v, ok := targetModel.Load().(string); ok && v != "" {
		return v
	}
	return defaultTarget
}

func currentTier() string {
	if v, ok := serviceTier.Load().(string); ok && v != "" {
		return v
	}
	return defaultServiceTier
}

func configure(raw []byte) error {
	var req lifecycleRequest
	if len(raw) > 0 {
		if errUnmarshal := json.Unmarshal(raw, &req); errUnmarshal != nil {
			return errUnmarshal
		}
	}
	cfg := pluginConfig{}
	if len(req.ConfigYAML) > 0 {
		if errUnmarshal := yaml.Unmarshal(req.ConfigYAML, &cfg); errUnmarshal != nil {
			return errUnmarshal
		}
	}
	isEnabled := true
	if cfg.Enabled != nil {
		isEnabled = *cfg.Enabled
	}
	enabled.Store(isEnabled)
	fastModel.Store(strings.TrimSpace(cfg.Model))
	targetModel.Store(strings.TrimSpace(cfg.Target))
	serviceTier.Store(strings.TrimSpace(cfg.ServiceTier))
	return nil
}

func pluginRegistration() registration {
	return registration{
		SchemaVersion: pluginabi.SchemaVersion,
		Metadata: pluginapi.Metadata{
			Name:             "codex-fast-tier",
			Version:          pluginVersion,
			Author:           "kktwo2923-creator",
			GitHubRepository: "https://github.com/kktwo2923-creator/cpa-plugin-codex-fast",
			ConfigFields: []pluginapi.ConfigField{
				{Name: "enabled", Type: pluginapi.ConfigFieldTypeBoolean, Description: "Enable the FAST model rewrite."},
				{Name: "model", Type: pluginapi.ConfigFieldTypeString, Description: "Client-facing model name that selects the fast tier (default gpt-6.3-astra-fast)."},
				{Name: "target", Type: pluginapi.ConfigFieldTypeString, Description: "Upstream model the fast name is rewritten to (default gpt-6.3-astra)."},
				{Name: "service_tier", Type: pluginapi.ConfigFieldTypeString, Description: "Service tier written into the request body (default priority)."},
			},
		},
		Capabilities: registrationCapability{RequestNormalizer: true, RequestInterceptor: true},
	}
}

func normalizeRequest(raw []byte) ([]byte, error) {
	var req pluginapi.RequestTransformRequest
	if errUnmarshal := json.Unmarshal(raw, &req); errUnmarshal != nil {
		return nil, errUnmarshal
	}
	body := req.Body
	if !enabled.Load() || !bodyHasModel(body, currentModel()) {
		return okEnvelope(pluginapi.PayloadResponse{Body: body})
	}
	updated, okRewrite := rewriteBody(body)
	if !okRewrite {
		return okEnvelope(pluginapi.PayloadResponse{Body: body})
	}
	return okEnvelope(pluginapi.PayloadResponse{Body: updated})
}

// interceptRequest handles request.intercept_before/after. RequestedModel is the
// client-facing name before any alias rewriting, so it is the reliable signal.
func interceptRequest(raw []byte) ([]byte, error) {
	var req pluginapi.RequestInterceptRequest
	if errUnmarshal := json.Unmarshal(raw, &req); errUnmarshal != nil {
		return nil, errUnmarshal
	}
	body := req.Body
	resp := pluginapi.RequestInterceptResponse{}
	if !enabled.Load() || len(body) == 0 {
		return okEnvelope(resp)
	}
	if !matchesFastModel(req.RequestedModel) && !matchesFastModel(req.Model) && !bodyHasModel(body, currentModel()) {
		return okEnvelope(resp)
	}
	updated, okRewrite := rewriteBody(body)
	if !okRewrite {
		return okEnvelope(resp)
	}
	resp.Body = updated
	return okEnvelope(resp)
}

func matchesFastModel(model string) bool {
	return strings.EqualFold(strings.TrimSpace(model), currentModel())
}

func bodyHasModel(body []byte, model string) bool {
	if len(body) == 0 || model == "" {
		return false
	}
	got := strings.TrimSpace(ojson.ParseBytes(body).Get("model").String())
	return strings.EqualFold(got, model)
}

func rewriteBody(body []byte) ([]byte, bool) {
	updated, errModel := ojson.SetBytes(body, "model", currentTarget())
	if errModel != nil {
		return nil, false
	}
	withTier, errTier := ojson.SetBytes(updated, "service_tier", currentTier())
	if errTier != nil {
		return nil, false
	}
	return withTier, true
}

func okEnvelope(v any) ([]byte, error) {
	raw, errMarshal := json.Marshal(v)
	if errMarshal != nil {
		return nil, errMarshal
	}
	return json.Marshal(envelope{OK: true, Result: raw})
}

func errorEnvelope(code, message string) []byte {
	raw, _ := json.Marshal(envelope{OK: false, Error: &envelopeError{Code: code, Message: message}})
	return raw
}

func writeResponse(response *C.cliproxy_buffer, raw []byte) {
	if response == nil || len(raw) == 0 {
		return
	}
	ptr := C.CBytes(raw)
	if ptr == nil {
		return
	}
	response.ptr = ptr
	response.len = C.size_t(len(raw))
}
