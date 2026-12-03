package cli

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/EfraHdz-git/owlid/internal/hubclient"
	"github.com/EfraHdz-git/owlid/internal/paths"
	"github.com/EfraHdz-git/owlid/internal/policy"
	"github.com/EfraHdz-git/owlid/internal/trust"
)

// On a machine linked to a hub, the owner's role in the pinned,
// admin-signed team roster bounds the profile (see policy.RoleFloor).
func init() {
	policy.RoleFloor = teamRole
	policy.TeamProfilePath = teamProfilePath
}

// teamProfilePath is the company profile file for role, when the hub link
// wrote one (signed by an admin, verified by hubclient.SyncProfile).
func teamProfilePath(role string) string {
	dir, err := paths.Dir()
	if err != nil {
		return ""
	}
	if r, err := os.ReadFile(filepath.Join(dir, hubclient.TeamProfileRole)); err != nil || strings.TrimSpace(string(r)) != role {
		return ""
	}
	return filepath.Join(dir, hubclient.TeamProfileFile)
}

func teamRole() string {
	dir, err := paths.Dir()
	if err != nil {
		return ""
	}
	link, err := hubclient.Load(dir)
	if err != nil || link == nil {
		return ""
	}
	t, err := trust.Open(dir, link.URL)
	if err != nil {
		return ""
	}
	return t.Role(link.User)
}
