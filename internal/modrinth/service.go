package modrinth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"path"
	"sync"
	"time"

	"github.com/jmoiron/sqlx"

	"github.com/sylphiras/phoenix-panel/internal/api"
	"github.com/sylphiras/phoenix-panel/internal/backups"
	"github.com/sylphiras/phoenix-panel/internal/models"
	"github.com/sylphiras/phoenix-panel/internal/settings"
	"github.com/sylphiras/phoenix-panel/internal/wings"
)

// Setting keys. They sit under phoenix:versions: so they show with the
// version switcher's settings.
const (
	KeyEnabled = "phoenix:versions:mods_enabled"
	KeyAPIURL  = "phoenix:versions:modrinth_url"
)

func init() {
	settings.RegisterDefaults(map[string]string{
		KeyEnabled: "true",
		KeyAPIURL:  "",
	})
}

// Install statuses.
const (
	StatusBackup     = "backup"
	StatusInstalling = "installing"
	StatusDone       = "done"
	StatusFailed     = "failed"
)

// staleAfter is how long an install may run before it is treated as
// interrupted (the panel restarted while it ran).
const staleAfter = 2 * time.Hour

// Install is a row of phoenix_mod_installs.
type Install struct {
	ID           uint64     `db:"id" json:"id"`
	ServerID     uint32     `db:"server_id" json:"-"`
	UserID       *uint32    `db:"user_id" json:"-"`
	Username     *string    `db:"username" json:"user"`
	Kind         string     `db:"kind" json:"kind"`
	ProjectID    string     `db:"project_id" json:"project_id"`
	ProjectTitle string     `db:"project_title" json:"title"`
	VersionID    string     `db:"version_id" json:"version_id"`
	VersionName  string     `db:"version_name" json:"version"`
	FilesTotal   int        `db:"files_total" json:"files_total"`
	FilesDone    int        `db:"files_done" json:"files_done"`
	Skipped      int        `db:"skipped" json:"skipped"`
	BackupUUID   *string    `db:"backup_uuid" json:"backup_uuid"`
	Status       string     `db:"status" json:"status"`
	Error        *string    `db:"error" json:"error"`
	CreatedAt    *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt    *time.Time `db:"updated_at" json:"updated_at"`
	FinishedAt   *time.Time `db:"finished_at" json:"finished_at"`
}

// Running reports whether the install is still in progress.
func (i *Install) Running() bool {
	if i.Status != StatusBackup && i.Status != StatusInstalling {
		return false
	}
	return i.UpdatedAt == nil || time.Since(*i.UpdatedAt) < staleAfter
}

// Service plans and runs installs.
type Service struct {
	DB       *sqlx.DB
	Wings    *wings.Client
	Backups  *backups.Service
	Settings *settings.Store
	Client   *Client
	Log      *slog.Logger

	// PollInterval is how often a running backup is checked.
	PollInterval time.Duration
	// BackupTimeout is how long to wait for the backup.
	BackupTimeout time.Duration

	wg     sync.WaitGroup
	hashes hashMemo
}

// Wait blocks until every install started by this Service has finished.
func (s *Service) Wait() { s.wg.Wait() }

// Enabled reports whether admins allow the mod browser.
func (s *Service) Enabled(ctx context.Context) bool { return s.Settings.Bool(ctx, KeyEnabled) }

const installColumns = `phoenix_mod_installs.*, users.username`
const installFrom = ` FROM phoenix_mod_installs LEFT JOIN users ON users.id = phoenix_mod_installs.user_id`

// History returns the latest installs of a server, newest first.
// Interrupted installs read as failed.
func (s *Service) History(ctx context.Context, serverID uint32, limit int) ([]Install, error) {
	out := []Install{}
	err := s.DB.SelectContext(ctx, &out, "SELECT "+installColumns+installFrom+" WHERE server_id = ? ORDER BY phoenix_mod_installs.id DESC LIMIT ?", serverID, limit)
	for i := range out {
		interrupted(&out[i])
	}
	return out, err
}

func interrupted(i *Install) {
	if (i.Status == StatusBackup || i.Status == StatusInstalling) && !i.Running() {
		i.Status = StatusFailed
		msg := "The install was interrupted."
		i.Error = &msg
	}
}

// Get returns one install of a server.
func (s *Service) Get(ctx context.Context, serverID uint32, id uint64) (*Install, error) {
	var i Install
	err := s.DB.GetContext(ctx, &i, "SELECT "+installColumns+installFrom+" WHERE server_id = ? AND phoenix_mod_installs.id = ?", serverID, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, api.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	interrupted(&i)
	return &i, nil
}

// Running returns the server's install in progress, or nil.
func (s *Service) Running(ctx context.Context, serverID uint32) (*Install, error) {
	h, err := s.History(ctx, serverID, 1)
	if err != nil || len(h) == 0 || !h[0].Running() {
		return nil, err
	}
	return &h[0], nil
}

// existing lists the file names in a server folder; a missing folder is
// empty.
func (s *Service) existing(ctx context.Context, srv *models.Server, node *models.Node, dir string) map[string]bool {
	out := map[string]bool{}
	if dir == "" {
		return out
	}
	list, err := s.Wings.ListDirectory(ctx, node, srv.UUID, "/"+dir)
	if err != nil {
		return out
	}
	for _, f := range list {
		if name, ok := f["name"].(string); ok {
			out[name] = true
		}
	}
	return out
}

// Plan works out an install for a server without changing anything.
func (s *Service) Plan(ctx context.Context, srv *models.Server, node *models.Node, req PlanRequest) (*Plan, error) {
	if !s.Enabled(ctx) {
		return nil, api.Forbidden("The mod browser is turned off on this panel.")
	}
	if k, ok := KindFor(req.ServerType, req.Kind); ok {
		req.Existing = s.existing(ctx, srv, node, k.Dir)
	}
	return s.Client.Plan(ctx, req)
}

// Request is an install a user confirmed.
type Request struct {
	PlanRequest
	// Backup takes a backup before any file changes.
	Backup bool
	// CleanMods deletes the mods folder before a modpack is installed.
	CleanMods bool
	UserID    uint32
}

// Start plans the install again, takes the backup if asked and installs
// in the background. Modpacks need the server to be stopped.
func (s *Service) Start(ctx context.Context, srv *models.Server, node *models.Node, req Request) (*Install, *Plan, error) {
	if !s.Enabled(ctx) {
		return nil, nil, api.Forbidden("The mod browser is turned off on this panel.")
	}
	running, err := s.Running(ctx, srv.ID)
	if err != nil {
		return nil, nil, err
	}
	if running != nil {
		return nil, nil, api.Conflict("An install is already running for this server.")
	}
	if req.Kind == KindModpack {
		details, err := s.Wings.ServerDetails(ctx, node, srv.UUID)
		if err != nil {
			return nil, nil, err
		}
		if state, _ := details["state"].(string); state != "" && state != "offline" {
			return nil, nil, display("Stop the server before installing a modpack.")
		}
	}
	plan, err := s.Plan(ctx, srv, node, req.PlanRequest)
	if err != nil {
		return nil, nil, err
	}
	if len(plan.Files) == 0 && len(plan.overrides) == 0 {
		return nil, nil, display("%s is already installed.", plan.Project.Title)
	}

	clean := req.CleanMods && plan.Kind == KindModpack
	inst, err := s.begin(ctx, srv, node, plan, req.Backup, clean, req.UserID, fmt.Sprintf("Before installing %s", plan.Project.Title))
	return inst, plan, err
}

// begin takes the backup if asked, records the install and runs it in
// the background.
func (s *Service) begin(ctx context.Context, srv *models.Server, node *models.Node, plan *Plan, backup, clean bool, userID uint32, backupName string) (*Install, error) {
	status := StatusInstalling
	var backupUUID *string
	if backup {
		name := trim(backupName, 191)
		b, err := s.Backups.Initiate(ctx, srv, backups.Options{Name: &name})
		if err != nil {
			return nil, err
		}
		backupUUID = &b.UUID
		status = StatusBackup
	}
	now := time.Now().UTC()
	title, versionName := trim(plan.Project.Title, 191), trim(plan.Version.VersionNumber, 191)
	total := len(plan.Files) + len(plan.overrides)
	res, err := s.DB.ExecContext(ctx, `INSERT INTO phoenix_mod_installs (server_id, user_id, kind, project_id, project_title, version_id, version_name, files_total, skipped, backup_uuid, status, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		srv.ID, nullUser(userID), plan.Kind, plan.Project.ID, title, plan.Version.ID, versionName, total, len(plan.Skipped), backupUUID, status, now, now)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	srvCopy, nodeCopy := *srv, *node
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.run(uint64(id), &srvCopy, &nodeCopy, plan, backupUUID, clean)
	}()
	return s.Get(ctx, srv.ID, uint64(id))
}

// errText is an error's message for users.
func errText(err error) string {
	var ae *api.Error
	if errors.As(err, &ae) && ae.Detail != "" {
		return ae.Detail
	}
	return err.Error()
}

func trim(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func nullUser(id uint32) any {
	if id == 0 {
		return nil
	}
	return id
}

func (s *Service) setStatus(ctx context.Context, id uint64, status string, failure error) {
	now := time.Now().UTC()
	var msg, finished any
	if failure != nil {
		msg = trim(errText(failure), 500)
	}
	if status == StatusDone || status == StatusFailed {
		finished = now
	}
	if _, err := s.DB.ExecContext(ctx, "UPDATE phoenix_mod_installs SET status = ?, error = ?, updated_at = ?, finished_at = ? WHERE id = ?", status, msg, now, finished, id); err != nil {
		s.Log.Error("saving a mod install failed", "id", id, "error", err)
	}
}

func (s *Service) progress(ctx context.Context, id uint64, done int) {
	if _, err := s.DB.ExecContext(ctx, "UPDATE phoenix_mod_installs SET files_done = ?, updated_at = ? WHERE id = ?", done, time.Now().UTC(), id); err != nil {
		s.Log.Warn("saving mod install progress failed", "id", id, "error", err)
	}
}

func (s *Service) run(id uint64, srv *models.Server, node *models.Node, plan *Plan, backupUUID *string, clean bool) {
	ctx, cancel := context.WithTimeout(context.Background(), staleAfter)
	defer cancel()
	if backupUUID != nil {
		if err := s.waitForBackup(ctx, *backupUUID); err != nil {
			s.Log.Warn("mod install stopped: backup failed", "server", srv.UUID, "error", err)
			s.setStatus(ctx, id, StatusFailed, err)
			return
		}
		s.setStatus(ctx, id, StatusInstalling, nil)
	}
	if err := s.apply(ctx, id, srv, node, plan, clean); err != nil {
		s.Log.Warn("mod install failed", "server", srv.UUID, "project", plan.Project.ID, "error", err)
		s.setStatus(ctx, id, StatusFailed, err)
		return
	}
	s.setStatus(ctx, id, StatusDone, nil)
}

func (s *Service) waitForBackup(ctx context.Context, backupUUID string) error {
	poll := s.PollInterval
	if poll <= 0 {
		poll = 3 * time.Second
	}
	limit := s.BackupTimeout
	if limit <= 0 {
		limit = 30 * time.Minute
	}
	deadline := time.Now().Add(limit)
	for {
		var b models.Backup
		if err := s.DB.GetContext(ctx, &b, "SELECT * FROM backups WHERE uuid = ?", backupUUID); err != nil {
			return err
		}
		if b.CompletedAt != nil {
			if !b.IsSuccessful {
				return errors.New("The backup failed, so no files were changed.")
			}
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("The backup did not finish in time, so no files were changed.")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(poll):
		}
	}
}

// apply downloads the files through Wings, then writes a modpack's
// config overrides.
func (s *Service) apply(ctx context.Context, id uint64, srv *models.Server, node *models.Node, plan *Plan, clean bool) error {
	if clean {
		root := "/"
		if err := s.Wings.DeleteFiles(ctx, node, srv.UUID, &root, []string{"mods"}); err != nil && wings.StatusOf(err) != 404 {
			return fmt.Errorf("The old mods folder could not be removed: %s", errText(err))
		}
	}
	done := 0
	for _, f := range plan.Files {
		dir := path.Join("/", path.Dir(f.Path))
		if err := s.Wings.PullFileWait(ctx, node, srv.UUID, f.URL, dir, path.Base(f.Path)); err != nil {
			return fmt.Errorf("Downloading %s failed: %s", f.Path, errText(err))
		}
		done++
		s.progress(ctx, id, done)
	}
	for _, o := range plan.overrides {
		b, err := readOverride(o)
		if err != nil {
			return fmt.Errorf("Reading %s from the modpack failed: %s", o.path, errText(err))
		}
		if err := s.Wings.WriteFile(ctx, node, srv.UUID, "/"+o.path, b); err != nil {
			return fmt.Errorf("Writing %s failed: %s", o.path, errText(err))
		}
		done++
		if done%20 == 0 || done == len(plan.Files)+len(plan.overrides) {
			s.progress(ctx, id, done)
		}
	}
	return s.removeReplaced(ctx, srv, node, plan)
}
