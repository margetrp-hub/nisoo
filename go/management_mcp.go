package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
)

type mgmtMCPConfig struct {
	SecretRef          string            `json:"secretRef"`
	EnvHeaderRefs      map[string]string `json:"envHeaderRefs,omitempty"`
	AllowedTools       []string          `json:"allowedTools"`
	AllowedAuthorities []string          `json:"allowedAuthorities"`
	ApprovalMode       string            `json:"approvalMode"`
	TimeoutSeconds     int               `json:"timeoutSeconds"`
}

type mgmtMCPServer struct {
	ID                 string            `json:"id"`
	Name               string            `json:"name"`
	Transport          string            `json:"transport"`
	Endpoint           string            `json:"endpoint"`
	Command            string            `json:"command"`
	Args               []string          `json:"args"`
	ToolPrefix         string            `json:"toolPrefix"`
	Enabled            bool              `json:"enabled"`
	SecretRef          string            `json:"secretRef"`
	AllowedTools       []string          `json:"allowedTools"`
	AllowedAuthorities []string          `json:"allowedAuthorities"`
	ApprovalMode       string            `json:"approvalMode"`
	TimeoutSeconds     int               `json:"timeoutSeconds"`
	CreatedAt          string            `json:"createdAt"`
	UpdatedAt          string            `json:"updatedAt"`
	EnvHeaderRefs      map[string]string `json:"-"`
}

func scanMgmtMCP(scanner interface{ Scan(...any) error }) (mgmtMCPServer, error) {
	var value mgmtMCPServer
	var argsJSON, configJSON string
	var enabled int
	err := scanner.Scan(
		&value.ID, &value.Name, &value.Transport, &value.Endpoint, &value.Command,
		&argsJSON, &value.ToolPrefix, &enabled, &configJSON, &value.CreatedAt, &value.UpdatedAt,
	)
	if err != nil {
		return value, err
	}
	value.Enabled = enabled == 1
	value.Args = decodeJSONStringList(argsJSON)
	if value.Args == nil {
		value.Args = []string{}
	}
	config := mgmtMCPConfig{
		AllowedTools: []string{}, AllowedAuthorities: []string{"admin"},
		ApprovalMode: "admin_only", TimeoutSeconds: 30,
	}
	if json.Unmarshal([]byte(configJSON), &config) != nil {
		config = mgmtMCPConfig{
			AllowedTools: []string{}, AllowedAuthorities: []string{"admin"},
			ApprovalMode: "admin_only", TimeoutSeconds: 30,
		}
	}
	if config.AllowedTools == nil {
		config.AllowedTools = []string{}
	}
	if config.AllowedAuthorities == nil {
		config.AllowedAuthorities = []string{"admin"}
	}
	if config.ApprovalMode == "" {
		config.ApprovalMode = "admin_only"
	}
	if config.TimeoutSeconds == 0 {
		config.TimeoutSeconds = 30
	}
	value.SecretRef = config.SecretRef
	value.EnvHeaderRefs = config.EnvHeaderRefs
	value.AllowedTools = config.AllowedTools
	value.AllowedAuthorities = config.AllowedAuthorities
	value.ApprovalMode = config.ApprovalMode
	value.TimeoutSeconds = config.TimeoutSeconds
	return value, nil
}

const mgmtMCPSelect = `
	SELECT id, name, transport, endpoint, command, args_json, tool_prefix, enabled,
		config_json, created_at, updated_at FROM mcp_servers`

func (s *coreConfigStore) mgmtMCPServer(id string) (mgmtMCPServer, bool, error) {
	return s.mgmtMCPServerContext(context.Background(), id)
}

func (s *coreConfigStore) mgmtMCPServerContext(ctx context.Context, id string) (mgmtMCPServer, bool, error) {
	value, err := scanMgmtMCP(s.readOrPrimaryDB().QueryRowContext(ctx, mgmtMCPSelect+" WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return value, false, nil
	}
	return value, err == nil, err
}

func (s *coreConfigStore) mgmtMCPServers() ([]mgmtMCPServer, error) {
	return s.mgmtMCPServersContext(context.Background())
}

func (s *coreConfigStore) mgmtMCPServersContext(ctx context.Context) ([]mgmtMCPServer, error) {
	rows, err := s.readOrPrimaryDB().QueryContext(ctx, mgmtMCPSelect+" ORDER BY name, id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []mgmtMCPServer{}
	for rows.Next() {
		value, scanErr := scanMgmtMCP(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

type mgmtMCPPayload struct {
	ID                 *string   `json:"id"`
	Name               *string   `json:"name"`
	Transport          *string   `json:"transport"`
	Endpoint           *string   `json:"endpoint"`
	Command            *string   `json:"command"`
	Args               *[]string `json:"args"`
	ToolPrefix         *string   `json:"toolPrefix"`
	Enabled            *bool     `json:"enabled"`
	SecretRef          *string   `json:"secretRef"`
	AllowedTools       *[]string `json:"allowedTools"`
	AllowedAuthorities *[]string `json:"allowedAuthorities"`
	ApprovalMode       *string   `json:"approvalMode"`
	TimeoutSeconds     *int      `json:"timeoutSeconds"`
}

var (
	mgmtMCPCreateFields = coreFieldSet(
		"id", "name", "transport", "endpoint", "command", "args", "toolPrefix", "enabled",
		"secretRef", "allowedTools", "allowedAuthorities", "approvalMode", "timeoutSeconds",
	)
	mgmtMCPUpdateFields = coreFieldSet(
		"name", "transport", "endpoint", "command", "args", "toolPrefix", "enabled",
		"secretRef", "allowedTools", "allowedAuthorities", "approvalMode", "timeoutSeconds",
	)
	mgmtMCPCallFields = coreFieldSet("toolName", "arguments", "authority", "approved")
)

func mgmtMCPAuthorities(values []string) ([]string, error) {
	values, err := normalizeCoreStrings(values, "allowedAuthorities", 2, 20)
	if err != nil {
		return nil, err
	}
	for _, value := range values {
		if value != "member" && value != "admin" {
			return nil, coreInvalid("allowedAuthorities contains unsupported values: " + value)
		}
	}
	return values, nil
}

func mgmtMCPEndpoint(value string) (string, error) {
	value, err := normalizeCoreText(value, "endpoint", 1000, true)
	if err != nil {
		return "", err
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Host == "" || parsed.User != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		if parsed != nil && parsed.User != nil {
			return "", coreInvalid("endpoint must be an HTTP URL without credentials")
		}
		return "", coreInvalid("endpoint must be an HTTP URL")
	}
	return strings.TrimSuffix(value, "/"), nil
}

func mgmtMCPValues(input mgmtMCPPayload, current *mgmtMCPServer) (mgmtMCPServer, error) {
	value := mgmtMCPServer{
		Transport: "http", ToolPrefix: "mcp", Args: []string{}, Enabled: false,
		AllowedTools: []string{}, AllowedAuthorities: []string{"admin"},
		ApprovalMode: "admin_only", TimeoutSeconds: 30,
	}
	if current != nil {
		value = *current
	}
	var err error
	if input.Name != nil {
		value.Name, err = normalizeCoreText(*input.Name, "name", 120, true)
		if err != nil {
			return value, err
		}
	} else if current == nil {
		return value, coreInvalid("name is required")
	}
	if input.Transport != nil {
		value.Transport, err = normalizeCoreText(strings.ToLower(*input.Transport), "transport", 20, true)
		if err != nil {
			return value, err
		}
	}
	if value.Transport != "http" && value.Transport != "sse" && value.Transport != "stdio" {
		return value, coreInvalid("transport is not supported")
	}
	if input.Enabled != nil {
		value.Enabled = *input.Enabled
	}
	if value.Transport == "stdio" {
		value.Endpoint = ""
		if input.Command != nil {
			value.Command, err = normalizeCoreText(*input.Command, "command", 240, true)
			if err != nil {
				return value, err
			}
		} else if value.Command == "" {
			return value, coreInvalid("command is required")
		}
		if value.Enabled && !nativeMCPStdioCommandAllowed(value.Command) {
			return value, coreInvalid("stdio command is not in ERDAI_MCP_STDIO_ALLOWLIST")
		}
		if input.Args != nil {
			value.Args, err = normalizeCoreStrings(*input.Args, "args", 64, 500)
			if err != nil {
				return value, err
			}
		}
	} else {
		value.Command = ""
		value.Args = []string{}
		if input.Endpoint != nil {
			value.Endpoint, err = mgmtMCPEndpoint(*input.Endpoint)
			if err != nil {
				return value, err
			}
		} else if value.Endpoint == "" {
			return value, coreInvalid("endpoint must be an HTTP URL")
		}
	}
	if input.ToolPrefix != nil {
		value.ToolPrefix, err = mgmtIdentifier(*input.ToolPrefix, "toolPrefix")
		if err != nil {
			return value, err
		}
	}
	if input.SecretRef != nil {
		value.SecretRef, err = normalizeCoreText(*input.SecretRef, "secretRef", 120, false)
		if err != nil {
			return value, err
		}
		if value.SecretRef != "" && !validNativeMCPEnvironmentReference(value.SecretRef) {
			return value, coreInvalid("secretRef must be an environment variable name, not a credential")
		}
	}
	if input.AllowedTools != nil {
		value.AllowedTools, err = normalizeCoreStrings(*input.AllowedTools, "allowedTools", 100, 160)
		if err != nil {
			return value, err
		}
	}
	if input.AllowedAuthorities != nil {
		value.AllowedAuthorities, err = mgmtMCPAuthorities(*input.AllowedAuthorities)
		if err != nil {
			return value, err
		}
	}
	if input.ApprovalMode != nil {
		value.ApprovalMode, err = normalizeCoreText(*input.ApprovalMode, "approvalMode", 20, true)
		if err != nil {
			return value, err
		}
	}
	if value.ApprovalMode != "auto" && value.ApprovalMode != "confirm" && value.ApprovalMode != "admin_only" && value.ApprovalMode != "admin_private_only" {
		return value, coreInvalid("approvalMode is not supported")
	}
	if mgmtContains(value.AllowedAuthorities, "member") && value.ApprovalMode == "auto" {
		return value, coreInvalid("member-accessible MCP servers require confirmation")
	}
	if mgmtContains(value.AllowedAuthorities, "member") && (value.ApprovalMode == "admin_only" || value.ApprovalMode == "admin_private_only") {
		return value, coreInvalid("admin_only MCP servers cannot be granted to members")
	}
	if input.TimeoutSeconds != nil {
		value.TimeoutSeconds = *input.TimeoutSeconds
	}
	if value.TimeoutSeconds < 1 || value.TimeoutSeconds > 300 {
		return value, coreInvalid("timeoutSeconds must be an integer between 1 and 300")
	}
	return value, nil
}

func mgmtMCPConfigFor(value mgmtMCPServer) mgmtMCPConfig {
	return mgmtMCPConfig{
		SecretRef: value.SecretRef, EnvHeaderRefs: value.EnvHeaderRefs,
		AllowedTools: value.AllowedTools, AllowedAuthorities: value.AllowedAuthorities,
		ApprovalMode: value.ApprovalMode, TimeoutSeconds: value.TimeoutSeconds,
	}
}

func (s *coreConfigStore) mgmtCreateMCP(r *http.Request) (mgmtMCPServer, error) {
	var input mgmtMCPPayload
	fields, err := decodeCoreObject(r, mgmtMCPCreateFields, "MCP server", &input)
	if err != nil {
		return mgmtMCPServer{}, err
	}
	if err = mgmtRejectNullFields(fields); err != nil {
		return mgmtMCPServer{}, err
	}
	id := ""
	if input.ID == nil {
		id, err = newCoreUUID()
	} else {
		id, err = mgmtIdentifier(*input.ID, "id")
	}
	if err != nil {
		return mgmtMCPServer{}, err
	}
	value, err := mgmtMCPValues(input, nil)
	if err != nil {
		return mgmtMCPServer{}, err
	}
	now := mgmtNow()
	_, err = s.db.Exec(`
		INSERT INTO mcp_servers (
			id, name, transport, endpoint, command, args_json, tool_prefix, enabled,
			config_json, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, id, value.Name, value.Transport, value.Endpoint, value.Command, mgmtJSON(value.Args),
		value.ToolPrefix, boolInt(value.Enabled), mgmtJSON(mgmtMCPConfigFor(value)), now, now)
	if err != nil {
		return mgmtMCPServer{}, mgmtConstraintError(err, "MCP server id or name already exists")
	}
	if err = s.mgmtAudit("create", "mcp_server", id, mgmtFieldNames(fields)); err != nil {
		return mgmtMCPServer{}, err
	}
	created, _, err := s.mgmtMCPServer(id)
	return created, err
}

func (s *coreConfigStore) mgmtUpdateMCP(r *http.Request, id string) (mgmtMCPServer, bool, error) {
	current, found, err := s.mgmtMCPServer(id)
	if err != nil || !found {
		return current, found, err
	}
	var input mgmtMCPPayload
	fields, err := decodeCoreObject(r, mgmtMCPUpdateFields, "MCP server", &input)
	if err != nil {
		return current, true, err
	}
	if err = mgmtRejectNullFields(fields); err != nil {
		return current, true, err
	}
	value, err := mgmtMCPValues(input, &current)
	if err != nil {
		return current, true, err
	}
	_, err = s.db.Exec(`
		UPDATE mcp_servers SET name = ?, transport = ?, endpoint = ?, command = ?,
			args_json = ?, tool_prefix = ?, enabled = ?, config_json = ?, updated_at = ?
		WHERE id = ?
	`, value.Name, value.Transport, value.Endpoint, value.Command, mgmtJSON(value.Args),
		value.ToolPrefix, boolInt(value.Enabled), mgmtJSON(mgmtMCPConfigFor(value)), mgmtNow(), id)
	if err != nil {
		return current, true, mgmtConstraintError(err, "MCP server id or name already exists")
	}
	if err = s.mgmtAudit("update", "mcp_server", id, mgmtFieldNames(fields)); err != nil {
		return current, true, err
	}
	updated, _, err := s.mgmtMCPServer(id)
	return updated, true, err
}

type mgmtMCPDiscoveredTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Allowed     bool           `json:"allowed"`
}

type mgmtMCPDiscovery struct {
	ServerID        string                  `json:"serverId"`
	ProtocolVersion string                  `json:"protocolVersion"`
	ServerInfo      map[string]any          `json:"serverInfo"`
	Tools           []mgmtMCPDiscoveredTool `json:"tools"`
}

func mgmtMCPClientAPIError(err error) error {
	code := nativeMCPErrorCode(err)
	status := http.StatusBadGateway
	message := "MCP request failed"
	if code == "timeout" {
		status = http.StatusGatewayTimeout
		message = "MCP request timed out"
	}
	return &coreAPIError{status: status, code: code, message: message}
}

type mgmtMCPDiscoveryResult struct {
	discovery mgmtMCPDiscovery
	found     bool
}

var mgmtMCPDiscoverFlight mgmtSingleflight[mgmtMCPDiscoveryResult]

func (a *AgentRuntime) mgmtDiscoverMCP(ctx context.Context, id string) (mgmtMCPDiscovery, bool, error) {
	flightKey := fmt.Sprintf("%p\x00%s", a, id)
	res, err := mgmtMCPDiscoverFlight.Do(ctx, flightKey, func(flightCtx context.Context) (mgmtMCPDiscoveryResult, error) {
		server, err := a.configStore.nativeMCPServer(id)
		if err != nil {
			if nativeMCPErrorCode(err) == "server_not_found" {
				return mgmtMCPDiscoveryResult{found: false}, nil
			}
			return mgmtMCPDiscoveryResult{found: true}, mgmtMCPClientAPIError(err)
		}
		if !server.Enabled {
			return mgmtMCPDiscoveryResult{found: true}, mgmtMCPClientAPIError(nativeMCPFailure("disabled", nil))
		}
		timeout := effectiveNativeMCPTimeout(server, runtimeMCPServer{})
		operationContext, cancel := context.WithTimeout(flightCtx, timeout)
		defer cancel()
		client, err := newNativeMCPTransportClient(operationContext, a.client, server, timeout, net.DefaultResolver)
		if client != nil {
			defer client.Close()
		}
		if err == nil {
			err = client.connect(operationContext)
		}
		var tools []nativeMCPTool
		if err == nil {
			tools, err = client.listTools(operationContext)
		}
		if err != nil {
			return mgmtMCPDiscoveryResult{found: true}, mgmtMCPClientAPIError(err)
		}
		discovered := make([]mgmtMCPDiscoveredTool, 0, len(tools))
		for _, tool := range tools {
			discovered = append(discovered, mgmtMCPDiscoveredTool{
				Name: tool.Name, Description: tool.Description, InputSchema: tool.InputSchema,
				Allowed: mgmtContains(server.AllowedTools, tool.Name),
			})
		}
		if err = a.configStore.mgmtAudit("discover", "mcp_server", id, []string{"toolCount"}); err != nil {
			return mgmtMCPDiscoveryResult{found: true}, err
		}
		protocolVersion, serverInfo := client.protocolDetails()
		if serverInfo == nil {
			serverInfo = map[string]any{}
		}
		return mgmtMCPDiscoveryResult{
			found: true,
			discovery: mgmtMCPDiscovery{
				ServerID: id, ProtocolVersion: protocolVersion,
				ServerInfo: serverInfo, Tools: discovered,
			},
		}, nil
	})
	return res.discovery, res.found, err
}

func mgmtMCPAuthError(server nativeMCPServerConfig, err error) error {
	switch nativeMCPErrorCode(err) {
	case "server_unavailable":
		if !server.Enabled {
			return mgmtMCPClientAPIError(nativeMCPFailure("disabled", nil))
		}
		return mgmtMCPClientAPIError(err)
	case "authority_mismatch":
		if server.ApprovalMode == "admin_only" || server.ApprovalMode == "admin_private_only" {
			return coreInvalid("this MCP server is restricted to administrators")
		}
		return coreInvalid("authority cannot use this MCP server")
	case "private_conversation_required":
		return coreInvalid("this MCP server is restricted to private administrator conversations")
	case "approval_required":
		return coreInvalid("this MCP call requires explicit confirmation")
	case "tool_not_allowed":
		return coreInvalid("tool is not in the MCP allow-list")
	case "invalid_approval_mode":
		return coreInvalid("approvalMode is not supported")
	default:
		return mgmtMCPClientAPIError(err)
	}
}

type mgmtMCPCallPayload struct {
	ToolName  *string        `json:"toolName"`
	Arguments map[string]any `json:"arguments"`
	Authority *string        `json:"authority"`
	Approved  *bool          `json:"approved"`
}

type mgmtMCPCallResult struct {
	ServerID  string          `json:"serverId"`
	ToolName  string          `json:"toolName"`
	Authority string          `json:"authority"`
	Result    json.RawMessage `json:"result"`
}

func (a *AgentRuntime) mgmtCallMCP(ctx context.Context, r *http.Request, id string) (mgmtMCPCallResult, bool, error) {
	var input mgmtMCPCallPayload
	fields, err := decodeCoreObject(r, mgmtMCPCallFields, "MCP call", &input)
	if err != nil {
		return mgmtMCPCallResult{}, true, err
	}
	if raw, ok := fields["toolName"]; !ok || strings.TrimSpace(string(raw)) == "null" || input.ToolName == nil {
		return mgmtMCPCallResult{}, true, coreInvalid("toolName is required")
	}
	if raw, ok := fields["arguments"]; ok && strings.TrimSpace(string(raw)) == "null" {
		return mgmtMCPCallResult{}, true, coreInvalid("arguments must be an object")
	}
	if raw, ok := fields["authority"]; ok && strings.TrimSpace(string(raw)) == "null" {
		return mgmtMCPCallResult{}, true, coreInvalid("authority must be a string")
	}
	toolName, err := normalizeCoreText(*input.ToolName, "toolName", 160, true)
	if err != nil {
		return mgmtMCPCallResult{}, true, err
	}
	authority := "member"
	if input.Authority != nil {
		authority, err = normalizeCoreText(*input.Authority, "authority", 20, true)
		if err != nil {
			return mgmtMCPCallResult{}, true, err
		}
	}
	if authority != "member" && authority != "admin" {
		return mgmtMCPCallResult{}, true, coreInvalid("authority is not supported")
	}
	arguments := input.Arguments
	if arguments == nil {
		arguments = map[string]any{}
	}
	if len(mgmtJSON(arguments)) > 50000 {
		return mgmtMCPCallResult{}, true, coreInvalid("arguments is too large")
	}
	server, err := a.configStore.nativeMCPServer(id)
	if err != nil {
		if nativeMCPErrorCode(err) == "server_not_found" {
			return mgmtMCPCallResult{}, false, nil
		}
		return mgmtMCPCallResult{}, true, mgmtMCPClientAPIError(err)
	}
	approved := input.Approved != nil && *input.Approved
	if authErr := authorizeNativeMCP(server, authority, approved, toolName); authErr != nil {
		return mgmtMCPCallResult{}, true, mgmtMCPAuthError(server, authErr)
	}
	timeout := effectiveNativeMCPTimeout(server, runtimeMCPServer{})
	operationContext, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	client, err := newNativeMCPTransportClient(operationContext, a.client, server, timeout, net.DefaultResolver)
	if client != nil {
		defer client.Close()
	}
	if err == nil {
		err = client.connect(operationContext)
	}
	var result json.RawMessage
	if err == nil {
		result, err = client.callTool(operationContext, toolName, arguments)
	}
	if err != nil {
		_ = a.configStore.mgmtAudit("call_failed", "mcp_tool", id+":"+toolName, []string{"authority", "errorCode"})
		return mgmtMCPCallResult{}, true, mgmtMCPClientAPIError(err)
	}
	if err = a.configStore.mgmtAudit("call_succeeded", "mcp_tool", id+":"+toolName, []string{"authority"}); err != nil {
		return mgmtMCPCallResult{}, true, err
	}
	return mgmtMCPCallResult{
		ServerID: id, ToolName: toolName, Authority: authority, Result: result,
	}, true, nil
}

func (a *AgentRuntime) handleManagementMCP(w http.ResponseWriter, r *http.Request, path string) error {
	s := a.configStore
	if path == "/api/v1/mcp/servers" {
		switch r.Method {
		case http.MethodGet:
			values, err := s.mgmtMCPServersContext(r.Context())
			if err == nil {
				mgmtWriteData(w, http.StatusOK, values)
			}
			return err
		case http.MethodPost:
			value, err := s.mgmtCreateMCP(r)
			if err == nil {
				mgmtWriteData(w, http.StatusCreated, value)
			}
			return err
		default:
			return mgmtMethodNotAllowed()
		}
	}
	const prefix = "/api/v1/mcp/servers/"
	if strings.HasSuffix(path, "/discover") {
		id, err := mgmtPathID(strings.TrimSuffix(path, "/discover"), prefix)
		if err != nil {
			return err
		}
		id, err = mgmtIdentifier(id, "id")
		if err != nil {
			return err
		}
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		value, found, err := a.mgmtDiscoverMCP(r.Context(), id)
		if err != nil {
			return err
		}
		if !found {
			return mgmtNotFound("MCP server")
		}
		mgmtWriteData(w, http.StatusOK, value)
		return nil
	}
	if strings.HasSuffix(path, "/sync-tools") {
		id, err := mgmtPathID(strings.TrimSuffix(path, "/sync-tools"), prefix)
		if err != nil {
			return err
		}
		id, err = mgmtIdentifier(id, "id")
		if err != nil {
			return err
		}
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		var payload struct {
			AllowedTools []string `json:"allowedTools"`
		}
		rawBody, readErr := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if readErr != nil {
			return coreInvalid("failed to read sync-tools request body")
		}
		if strings.TrimSpace(string(rawBody)) != "" {
			if unmarshalErr := json.Unmarshal(rawBody, &payload); unmarshalErr != nil {
				return coreInvalid("invalid JSON payload for sync-tools")
			}
		}
		value, found, err := a.syncMCPServerAllowedTools(r.Context(), id, payload.AllowedTools)
		if err != nil {
			return err
		}
		if !found {
			return mgmtNotFound("MCP server")
		}
		mgmtWriteData(w, http.StatusOK, value)
		return nil
	}
	if strings.HasSuffix(path, "/call") {
		id, err := mgmtPathID(strings.TrimSuffix(path, "/call"), prefix)
		if err != nil {
			return err
		}
		id, err = mgmtIdentifier(id, "id")
		if err != nil {
			return err
		}
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		value, found, err := a.mgmtCallMCP(r.Context(), r, id)
		if err != nil {
			return err
		}
		if !found {
			return mgmtNotFound("MCP server")
		}
		mgmtWriteData(w, http.StatusOK, value)
		return nil
	}
	id, err := mgmtPathID(path, prefix)
	if err != nil {
		return err
	}
	id, err = mgmtIdentifier(id, "id")
	if err != nil {
		return err
	}
	switch r.Method {
	case http.MethodGet:
		value, found, err := s.mgmtMCPServerContext(r.Context(), id)
		if err != nil {
			return err
		}
		if !found {
			return mgmtNotFound("MCP server")
		}
		mgmtWriteData(w, http.StatusOK, value)
		return nil
	case http.MethodPut:
		value, found, err := s.mgmtUpdateMCP(r, id)
		if err != nil {
			return err
		}
		if !found {
			return mgmtNotFound("MCP server")
		}
		mgmtWriteData(w, http.StatusOK, value)
		return nil
	case http.MethodDelete:
		result, err := s.db.Exec("DELETE FROM mcp_servers WHERE id = ?", id)
		if err != nil {
			return err
		}
		if _, err = mgmtDeleteResult(result, "MCP server"); err != nil {
			return err
		}
		if err = s.mgmtAudit("delete", "mcp_server", id, nil); err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, map[string]any{"id": id, "deleted": true})
		return nil
	default:
		return mgmtMethodNotAllowed()
	}
}
