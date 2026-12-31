// Package bootstrap wires configuration, storage and HTTP without domain logic.
package bootstrap

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"regexp"
	"time"

	"github.com/alibaba/open-guardrail/extension/resource/httpclient"
	"github.com/alibaba/open-guardrail/internal/adapters/httpapi"
	"github.com/alibaba/open-guardrail/internal/adapters/storage"
	"github.com/alibaba/open-guardrail/internal/application/audit"
	"github.com/alibaba/open-guardrail/internal/application/capability"
	runapp "github.com/alibaba/open-guardrail/internal/application/run"
	"github.com/alibaba/open-guardrail/internal/application/spec"
	"github.com/alibaba/open-guardrail/internal/config"
)

var validInstanceID = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,128}$`)

type ServeOptions struct {
	// WrapHandler optionally wraps the API handler using the resolved public origin.
	WrapHandler func(http.Handler, string) http.Handler
}

func Serve(ctx context.Context, c config.Config, logger *slog.Logger) error {
	return ServeWithOptions(ctx, c, logger, ServeOptions{})
}

func ServeWithOptions(ctx context.Context, c config.Config, logger *slog.Logger, opts ServeOptions) error {
	instanceID := os.Getenv("OPEN_GUARDRAIL_INSTANCE_ID")
	if instanceID != "" && !validInstanceID.MatchString(instanceID) {
		return errors.New("invalid OPEN_GUARDRAIL_INSTANCE_ID")
	}
	startup, cancel := context.WithTimeout(ctx, config.StartupTimeout)
	defer cancel()
	options := httpapi.Options{Logger: logger, TrustedOperatorNamespace: c.TrustedOperatorNamespace, InstanceID: instanceID}
	store, err := storage.Open(startup, c)
	if err != nil {
		return err
	}
	defer store.Close()
	if c.TrustedOperatorNamespace != "" {
		options.Workspaces = store
	}
	listener, err := net.Listen("tcp", c.Listen)
	if err != nil {
		return errors.New("cannot listen on configured address; check host and port availability")
	}
	defer listener.Close()
	origin := c.PublicURL
	if origin == "" {
		origin = "http://" + listener.Addr().String()
	}
	options.Origin = origin
	if options.TrustedOperatorNamespace == "" {
		options.Audits = audit.New(store.Audits())
	}
	options.ModelSpecs, options.ModelRuns = spec.New(store.Specs()), runapp.New(store.Runs()).WithScenePlugins(scenePlugins(store.Specs()))
	handler := httpapi.New(store, options)
	if opts.WrapHandler != nil {
		handler = opts.WrapHandler(handler, origin)
	}
	server := &http.Server{
		Handler: handler, ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout: 15 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second,
		MaxHeaderBytes: 1 << 20,
	}
	logger.Info("server ready", "url", "http://"+listener.Addr().String(), "database", c.Database.Driver)
	if options.TrustedOperatorNamespace != "" {
		logger.Info("API-only access enabled; use the HTTP API")
	}
	if store.StorageCapability().SupportLevel == capability.SupportOfficialLocal {
		logger.Info("local storage", "data_dir", c.DataDir)
	}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	select {
	case err := <-done:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return errors.New("HTTP server stopped unexpectedly")
	case <-ctx.Done():
		logger.Info("server shutting down")
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			_ = server.Close()
			return errors.New("HTTP shutdown timed out")
		}
		return nil
	}
}

func scenePlugins(specs *storage.Specs) func(context.Context, runapp.Scope, string) (runapp.ScenePlugins, error) {
	return func(ctx context.Context, scope runapp.Scope, key string) (runapp.ScenePlugins, error) {
		scene, err := specs.GetSceneModel(ctx, spec.Scope{WorkspaceID: scope.WorkspaceID, ProjectID: scope.ProjectID}, key)
		var result runapp.ScenePlugins
		if errors.Is(err, spec.ErrNotFound) {
			return result, runapp.ErrNotFound
		}
		if err != nil || scene.Plugins == nil {
			return result, err
		}
		if e := scene.Plugins.ChangeSet; e != nil {
			result.Enricher, err = httpclient.New(e.URL)
			if err != nil {
				return result, err
			}
		}
		if e := scene.Plugins.BindingCandidates; e != nil {
			result.Resolver, err = httpclient.New(e.URL)
		}
		return result, err
	}
}
