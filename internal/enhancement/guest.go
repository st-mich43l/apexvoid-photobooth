package enhancement

// PE-4 guest choice.
//
// A booth session in a guest mode freezes, inside its enhancement snapshot, the
// looks the operator allowed at that moment and which one is selected. The
// snapshot's own top-level fields stay the effective recipe, so rendering (and an
// older build reading the library) needs to know nothing about guests.

// Guest policy modes.
const (
	GuestLocked    = "operator_locked" // the operator's style is used; guests choose nothing
	GuestSelection = "guest_selection" // the guest chooses before capture; the choice is then fixed
	GuestFlexible  = "guest_flexible"  // the guest may also change it until the composition is confirmed
)

// OriginalLookID is the built-in "no processing" look.
const OriginalLookID = "original"

// SessionLook is one allowed look, frozen with its complete recipe.
type SessionLook struct {
	ID       string   `json:"id"`
	Name     string   `json:"name,omitempty"` // operator's label; "" = derived from the style
	PresetID string   `json:"presetId,omitempty"`
	Beauty   string   `json:"beauty,omitempty"`  // off | natural | soft | studio
	Limited  bool     `json:"limited,omitempty"` // skin enhancement was unavailable: colour only
	Recipe   Snapshot `json:"recipe"`
}

// GuestSession is the guest-choice state of one session.
type GuestSession struct {
	Mode     string        `json:"mode"`
	LookID   string        `json:"lookId"`
	Revision int           `json:"revision"` // increases with every change of look
	Approved bool          `json:"approved,omitempty"`
	Looks    []SessionLook `json:"looks"`
	// The two presentation choices of the policy, frozen with it.
	Thumbnails      bool `json:"thumbnails,omitempty"`
	RequirePreviews bool `json:"requirePreviews,omitempty"`
}

// Look returns the frozen look with the given id.
func (g *GuestSession) Look(id string) (SessionLook, bool) {
	if g == nil {
		return SessionLook{}, false
	}
	for _, l := range g.Looks {
		if l.ID == id {
			return l, true
		}
	}
	return SessionLook{}, false
}

// WithLook returns the snapshot a session has after choosing a look: that look's
// recipe, carrying the same guest block with the new choice.
func (g GuestSession) WithLook(l SessionLook, revision int) Snapshot {
	s := l.Recipe
	g.LookID, g.Revision, g.Approved = l.ID, revision, false
	s.Guest = &g
	return s
}
