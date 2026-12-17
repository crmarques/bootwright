package driver

import (
	"testing"

	"github.com/crmarques/bootwright/addons/gitlab/driver/gitlabtest"
	"github.com/crmarques/bootwright/addons/gitserver"
	"github.com/crmarques/bootwright/addons/gitserver/gitservertest"
)

type labControl struct{ *gitlabtest.Lab }

func (c labControl) Writes() int         { return c.Lab.Writes }
func (c labControl) RevokeReader()       { c.Lab.RevokedReader = true }
func (c labControl) Outage(on bool)      { c.Lab.DropReader = on }
func (c labControl) ServerError(on bool) { c.Lab.ServerError = on }
func (c labControl) StrandPending() bool { c.Lab.State.Pending = 1; return true }

func TestGitServerConformance(t *testing.T) {
	// Proves: GIT-67
	gitservertest.Run(t, func(t *testing.T) gitservertest.Target {
		lab := &gitlabtest.Lab{NoGroup: true}
		return gitservertest.Target{
			Factory: New,
			Config:  lab.Start(t),
			Project: gitserver.Project{Path: gitlabtest.Project, Branch: "main", Marker: "mark", ReaderName: "fixture", Operation: "temporary"},
			Control: labControl{lab},
		}
	})
}
