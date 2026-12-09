package managedservice

import "github.com/crmarques/bootwright/internal/adapterprotocol"

type UnitState string

func (UnitState) Values() []string {
	return []string{"active", "activating", "deactivating", "inactive", "failed"}
}

func (u *UnitState) UnmarshalText(text []byte) error {
	return adapterprotocol.ParseEnum(u, text, u.Values())
}
