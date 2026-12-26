package ctlcmd

import (
	"crypto/rand"
	"encoding/hex"
	"regexp"
	"time"
)

const runResponseLimit = 2 << 20

var validRunResourceID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.:-]{0,127}$`)

const waitDeadlineGrace = 5 * time.Second

var waitContactTimeout = 30 * time.Second

func newOperationID() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	return "op_" + hex.EncodeToString(value[:]), nil
}

func newRunClient(server, token string) (*apiClient, error) {
	return newCompatibleClient(server, token, runResponseLimit)
}
