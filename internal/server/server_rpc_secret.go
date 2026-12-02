package server

import (
	"dm/internal/wire"
)

// reqSecretRegister answers the secret-register action.
func (s *server) reqSecretRegister(cl *client, m wire.Msg) {
	s.secretRegister(cl, m)
}

// reqSecretList answers the secret-list action.
func (s *server) reqSecretList(cl *client, m wire.Msg) {
	s.secretList(cl, m)
}

// reqSecretRevoke answers the secret-revoke action.
func (s *server) reqSecretRevoke(cl *client, m wire.Msg) {
	s.secretRevoke(cl, m)
}

// reqSecretUse answers the secret-use action.
func (s *server) reqSecretUse(cl *client, m wire.Msg) {
	s.secretUse(cl, m)
}

// reqSecretHydrate answers the secret-hydrate action.
func (s *server) reqSecretHydrate(cl *client, m wire.Msg) {
	s.secretHydrate(cl, m)
}

// reqSecretType answers the secret-type action.
func (s *server) reqSecretType(cl *client, m wire.Msg) {
	s.secretType(cl, m)
}

// reqSecretCover answers the secret-cover action.
func (s *server) reqSecretCover(cl *client, m wire.Msg) {
	s.secretCover(cl, m)
}

// reqSecretSync answers the secret-sync action.
func (s *server) reqSecretSync(cl *client, m wire.Msg) {
	s.secretSync(cl, m)
}
