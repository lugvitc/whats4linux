package wa

import (
	"context"
	"database/sql"
	"path/filepath"

	"go.mau.fi/whatsmeow/store/sqlstore"
	waLog "go.mau.fi/whatsmeow/util/log"
	"testing"

	"go.mau.fi/whatsmeow/proto/waCompanionReg"
	waStore "go.mau.fi/whatsmeow/store"
	"google.golang.org/protobuf/proto"
)

func TestConfigureHistorySync(t *testing.T) {
	original := proto.Clone(waStore.DeviceProps)
	t.Cleanup(func() { waStore.DeviceProps = original.(*waCompanionReg.DeviceProps) })

	waStore.DeviceProps.RequireFullSync = nil
	waStore.DeviceProps.HistorySyncConfig = nil
	configureHistorySync()

	if !waStore.DeviceProps.GetRequireFullSync() {
		t.Fatal("full history sync was not requested")
	}
	config := waStore.DeviceProps.GetHistorySyncConfig()
	if config == nil || !config.GetOnDemandReady() || !config.GetCompleteOnDemandReady() {
		t.Fatal("on-demand history sync was not advertised")
	}
	if config.GetInitialSyncMaxMessagesPerChat() == 0 || config.GetFullSyncDaysLimit() == 0 {
		t.Fatal("initial history sync limits were not configured")
	}
}

func TestNewClient(t *testing.T) {
	original := proto.Clone(waStore.DeviceProps)
	t.Cleanup(func() { waStore.DeviceProps = original.(*waCompanionReg.DeviceProps) })
	ctx := context.Background()
	db, err := sql.Open("sqlite3", "file:"+filepath.Join(t.TempDir(), "s.db")+"?_foreign_keys=on")
	if err != nil {
		t.Fatal(err)
	}
	container := sqlstore.NewWithDB(db, "sqlite3", waLog.Noop)
	if err := container.Upgrade(ctx); err != nil {
		t.Fatal(err)
	}
	cli, err := NewClient(ctx, container, waLog.Noop)
	if err != nil {
		t.Fatal(err)
	}
	if !cli.EmitAppStateEventsOnFullSync || cli.Store.ID != nil {
		t.Fatalf("client %+v", cli)
	}
	if cli, err := NewClient(ctx, container, nil); err != nil || cli == nil {
		t.Fatalf("default logger: %v", err)
	}
	_ = container.Close()
	if _, err := NewClient(ctx, container, waLog.Noop); err == nil {
		t.Fatal("closed container accepted")
	}
}
