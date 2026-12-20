package alerts

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/sylphiras/phoenix-panel/internal/activity"
	"github.com/sylphiras/phoenix-panel/internal/models"
)

// activityEvent describes an activity log event webhooks can receive.
type activityEvent struct {
	subscription string
	level        string
	title        string // %s is the server's name
}

// activityEvents are the activity log events sent to webhooks. File edits,
// console commands and similar busy events are left out on purpose.
var activityEvents = map[string]activityEvent{
	"server:power.start":             {EventPower, LevelInfo, "%s was started"},
	"server:power.stop":              {EventPower, LevelInfo, "%s was stopped"},
	"server:power.restart":           {EventPower, LevelInfo, "%s was restarted"},
	"server:power.kill":              {EventPower, LevelWarning, "%s was killed"},
	"server:backup.complete":         {EventBackup, LevelResolved, "A backup of %s finished"},
	"server:backup.fail":             {EventBackup, LevelCritical, "A backup of %s failed"},
	"server:backup.restore-complete": {EventBackup, LevelResolved, "A backup of %s was restored"},
	"server:backup.restore-failed":   {EventBackup, LevelCritical, "Restoring a backup of %s failed"},
	"server:subuser.create":          {EventAccess, LevelInfo, "A subuser was added to %s"},
	"server:subuser.update":          {EventAccess, LevelInfo, "A subuser's permissions on %s changed"},
	"server:subuser.delete":          {EventAccess, LevelInfo, "A subuser was removed from %s"},
	"server:reinstall":               {EventChanges, LevelWarning, "%s is being reinstalled"},
	"server:startup.edit":            {EventChanges, LevelInfo, "The startup settings of %s changed"},
	"server:startup.image":           {EventChanges, LevelInfo, "The Docker image of %s changed"},
	"server:settings.rename":         {EventChanges, LevelInfo, "%s was renamed"},
	"server:version.switch":          {EventChanges, LevelInfo, "%s switched to another version"},
	"server:mods.install":            {EventChanges, LevelInfo, "Content from Modrinth was installed on %s"},
	"server:mods.update":             {EventChanges, LevelInfo, "Mods or plugins on %s were updated from Modrinth"},
	"server:mods.remove":             {EventChanges, LevelInfo, "Mods or plugins were removed from %s"},
}

// ActivityEvents lists the activity log events webhooks receive, by
// subscription, for the documentation and the UI.
func ActivityEvents() map[string][]string {
	out := map[string][]string{}
	for name, e := range activityEvents {
		out[e.subscription] = append(out[e.subscription], name)
	}
	return out
}

// OnActivity sends an activity log entry to the webhooks that want it. It
// is the activity logger's OnLog hook and returns at once.
func (s *Service) OnActivity(ctx context.Context, e *activity.Entry) {
	def, ok := activityEvents[e.Event]
	if !ok {
		return
	}
	var serverID uint32
	for _, sub := range e.Subjects {
		if sub.Type == models.MorphServer {
			serverID = uint32(sub.ID)
		}
	}
	if serverID == 0 {
		return
	}
	entry := *e
	s.init()
	s.inflight.Add(1)
	go func() {
		defer s.inflight.Done()
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		s.sendActivity(ctx, &entry, def, serverID)
	}()
}

func (s *Service) sendActivity(ctx context.Context, e *activity.Entry, def activityEvent, serverID uint32) {
	if !s.Settings.Bool(ctx, KeyEnabled) {
		return
	}
	hooks, err := s.webhooks(ctx, ReadDefaults(ctx, s.Settings))
	if err != nil {
		s.Log.Warn("reading webhooks failed", "error", err)
		return
	}
	hooks = matching(hooks, def.subscription, &serverID)
	if len(hooks) == 0 {
		return
	}
	var srv serverRow
	if err := s.DB.GetContext(ctx, &srv, "SELECT "+serverCols+" FROM servers WHERE id = ?", serverID); err != nil {
		return
	}
	a := Alert{
		Kind: KindActivity, Level: def.level, Title: fmt.Sprintf(def.title, srv.Name), Server: srv.ref(),
		URL: s.serverURL(srv.Identifier), Time: s.now(), Activity: e.Event, subscription: def.subscription,
	}
	if e.ActorID != nil && e.ActorType != nil && *e.ActorType == models.MorphUser {
		_ = s.DB.GetContext(ctx, &a.Actor, "SELECT username FROM users WHERE id = ?", *e.ActorID)
	}
	if e.Properties != nil && e.Properties.Len() > 0 {
		if b, err := json.Marshal(e.Properties); err == nil {
			_ = json.Unmarshal(b, &a.Properties)
		}
	}
	var details []string
	if a.Actor != "" {
		details = append(details, "By "+a.Actor+".")
	}
	for _, k := range []string{"name", "email", "image", "version", "old", "new"} {
		if v, ok := a.Properties[k]; ok && v != nil && fmt.Sprint(v) != "" {
			details = append(details, fmt.Sprintf("%s: %v", strings.ToUpper(k[:1])+k[1:], v))
		}
	}
	a.Message = strings.Join(details, " ")
	s.Dispatch(ctx, a, hooks)
}
