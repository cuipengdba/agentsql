package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/cuipengdba/agentsql/internal/auth"
	executor "github.com/cuipengdba/agentsql/internal/authorizedexecute"
	"github.com/cuipengdba/agentsql/internal/bootstrap"
	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/store"
	"github.com/cuipengdba/agentsql/internal/version"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"
)

// Options configures one authenticated stdio MCP server.
type Options struct {
	APIKey      string
	Runtime     *bootstrap.Runtime
	Logger      zerolog.Logger
	Version     string
	B5          B5Options
	SealedStdio bool
}

// Server owns the SDK server and the immutable bound-Agent handlers.
type Server struct {
	sdk      *mcp.Server
	handlers *toolHandlers
	b5       B5Options
}

// NewServer authenticates the stdio API key once and registers the base tools
// plus the production-selected B5 tools.
func NewServer(ctx context.Context, options Options) (*Server, error) {
	if ctx == nil {
		return nil, fmt.Errorf("create MCP server: context is required")
	}
	if strings.TrimSpace(options.APIKey) == "" {
		return nil, fmt.Errorf("create MCP server: API key is required")
	}
	if options.Runtime == nil || options.Runtime.Store == nil {
		return nil, fmt.Errorf("create MCP server: runtime is incomplete")
	}
	agent, err := auth.NewAuthenticator(options.Runtime.Store.Agents()).Authenticate(ctx, options.APIKey)
	if err != nil || options.Runtime.Pipeline.IsCASBridgeAgent(agent.ID) {
		return nil, fmt.Errorf("create MCP server: authentication failed")
	}
	serverVersion := strings.TrimSpace(options.Version)
	if serverVersion == "" {
		serverVersion = version.Version
	}
	return buildBoundServerWithVersion(
		agent,
		options.APIKey,
		options.Runtime,
		options.Logger,
		serverVersion,
		options.B5,
	)
}

func buildBoundServer(
	agent model.Agent,
	plainKey string,
	runtime *bootstrap.Runtime,
	logger zerolog.Logger,
) (*Server, error) {
	return buildBoundServerWithVersion(agent, plainKey, runtime, logger, version.Version, B5Options{})
}

func buildBoundServerWithVersion(
	agent model.Agent,
	plainKey string,
	runtime *bootstrap.Runtime,
	logger zerolog.Logger,
	version string,
	b5Options ...B5Options,
) (*Server, error) {
	return buildBoundServerWithOptions(agent, plainKey, runtime, logger, version, nil, b5Options...)
}

func buildBoundServerWithOptions(
	agent model.Agent,
	plainKey string,
	runtime *bootstrap.Runtime,
	logger zerolog.Logger,
	version string,
	sdkOptions *mcp.ServerOptions,
	b5Options ...B5Options,
) (*Server, error) {
	if runtime == nil || runtime.Store == nil || runtime.Pipeline == nil {
		return nil, fmt.Errorf("build bound MCP server: runtime is incomplete")
	}
	if strings.TrimSpace(agent.ID) == "" || strings.TrimSpace(agent.TenantID) == "" || agent.Status != "active" {
		return nil, fmt.Errorf("build bound MCP server: Agent is invalid or inactive")
	}
	switch agent.Level {
	case "readonly", "dml", "ddl":
	default:
		return nil, fmt.Errorf("build bound MCP server: Agent level is invalid")
	}
	if strings.TrimSpace(plainKey) == "" {
		return nil, fmt.Errorf("build bound MCP server: API key is required")
	}
	var b5 B5Options
	if len(b5Options) != 0 {
		b5 = b5Options[0]
	}
	if err := b5.validate(); err != nil {
		return nil, fmt.Errorf("build bound MCP server: %w", err)
	}
	sdkServer := mcp.NewServer(&mcp.Implementation{Name: "agentsql", Version: version}, sdkOptions)
	handlers := &toolHandlers{
		runtime:   runtime,
		agent:     cloneAgent(agent),
		apiKey:    plainKey,
		logger:    logger,
		schemaFor: runtime.ListDatasourceSchema,
	}
	if runtime.Pipeline.IsCASBridgeAgent(agent.ID) {
		registerCASQuery(sdkServer, handlers)
		return &Server{sdk: sdkServer, handlers: handlers}, nil
	}
	registerTools(sdkServer, handlers)
	// A task grant is a single-query capability. Excluding every other tool at
	// registration prevents a temporary key from reaching approval or B5 paths.
	if b5.B5Sessions && agent.TaskGrantID == "" {
		registerB5Tools(sdkServer, handlers, b5)
	}
	return &Server{sdk: sdkServer, handlers: handlers, b5: b5}, nil
}

// RunStdioStreams serves standard newline-delimited MCP over the supplied
// streams. It permits end-to-end testing without replacing process stdin/stdout.
func (server *Server) RunStdioStreams(ctx context.Context, reader io.ReadCloser, writer io.WriteCloser) error {
	return server.runStdioStreams(ctx, reader, writer, false)
}

// RunSealedStdioStreams retains the v0.5.0 length-prefixed wire format for
// existing custom integrations that explicitly opt in to it.
func (server *Server) RunSealedStdioStreams(ctx context.Context, reader io.ReadCloser, writer io.WriteCloser) error {
	return server.runStdioStreams(ctx, reader, writer, true)
}

func (server *Server) runStdioStreams(ctx context.Context, reader io.ReadCloser, writer io.WriteCloser, sealed bool) error {
	if server == nil || server.sdk == nil || server.handlers == nil || reader == nil || writer == nil {
		return errors.New("run MCP stdio streams: incomplete server or streams")
	}
	tenantContext, err := store.WithTenant(ctx, server.handlers.agent.TenantID)
	if err != nil {
		return fmt.Errorf("run MCP stdio streams: Agent tenant is required: %w", err)
	}
	transport := &mcp.IOTransport{}
	if sealed {
		transport.Reader = newSealedLineReader(reader, executor.DefaultLimits.EnvelopeBytes)
		transport.Writer = newSealedLineWriter(writer, executor.DefaultLimits.EnvelopeBytes)
	} else {
		transport.Reader = newBoundedJSONLineReader(reader, executor.DefaultLimits.FrameBytes)
		transport.Writer = newBoundedJSONLineWriter(writer, executor.DefaultLimits.EnvelopeBytes)
	}
	if sealed {
		err = server.sdk.Run(tenantContext, legacyProtocolTransport{Transport: transport})
	} else {
		err = server.sdk.Run(tenantContext, transport)
	}
	if server.b5.B5Sessions && server.b5.Service != nil {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		shutdownErr := server.b5.Service.Shutdown(shutdownCtx)
		cancel()
		err = errors.Join(err, shutdownErr)
	}
	return err
}

// RunStdio blocks while serving MCP JSON-RPC on stdin/stdout. This function
// itself never writes stdout; the SDK owns the protocol channel exclusively.
func RunStdio(ctx context.Context, options Options) error {
	server, err := NewServer(ctx, options)
	if err != nil {
		return err
	}
	serverVersion := strings.TrimSpace(options.Version)
	if serverVersion == "" {
		serverVersion = version.Version
	}
	options.Logger.Info().
		Str("agent_id", server.handlers.agent.ID).
		Str("version", serverVersion).
		Msg("MCP stdio server started")
	var runErr error
	if options.SealedStdio {
		runErr = server.RunSealedStdioStreams(ctx, os.Stdin, os.Stdout)
	} else {
		runErr = server.RunStdioStreams(ctx, os.Stdin, os.Stdout)
	}
	if runErr != nil {
		return fmt.Errorf("run MCP stdio server: %w", runErr)
	}
	return nil
}

func cloneAgent(agent model.Agent) model.Agent {
	cloned := agent
	if agent.Owner != nil {
		owner := *agent.Owner
		cloned.Owner = &owner
	}
	if agent.ExpiresAt != nil {
		expiresAt := *agent.ExpiresAt
		cloned.ExpiresAt = &expiresAt
	}
	return cloned
}
