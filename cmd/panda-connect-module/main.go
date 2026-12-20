// Command panda-connect-module serves read-only Bambu Lab X1 Carbon monitoring
// as a Prusa Connect out-of-process driver module over sdk/driverwire.
package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
	"github.com/prusa3d/prusa-connect/sdk/driverwire"
	"github.com/prusa3d/prusa-connect/sdk/wirerpc"
	"github.com/skaronator/panda-connect/internal/bambu"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, log); err != nil {
		log.Error("panda-connect module exited with error", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, log *slog.Logger) error {
	return driverwire.Run(ctx, driverwire.Options{
		Name:    bambu.X1CModuleName,
		Version: bambu.X1CModuleVersion,
		Logger:  log,
		Build: func(settings json.RawMessage, _ wirerpc.Grants, logger *slog.Logger) (connectorapi.Driver, error) {
			return bambu.NewX1C(connectorapi.Spec{Config: settings, Logger: logger})
		},
	})
}
