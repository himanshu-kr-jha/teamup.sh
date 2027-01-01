package org

// Pictures pass the virus scanner (.scratch/mail/spec.md, section 11,
// "Files": avatars, the logo, call backgrounds and call pictures arrive as
// request bodies Go holds whole, and are scanned before they are decoded or
// saved).

import (
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/files"
	"github.com/teamup/teamup/internal/httpx"
	"github.com/teamup/teamup/internal/virusscan"
)

// pictureName is the file a refused picture is named as: the requests carry
// no file name.
const pictureName = "That picture"

// SetScanner is the virus scanner pictures pass; without one they pass
// unscanned, as on a server with no scanner.
func (s *Service) SetScanner(scanner virusscan.Scanner) { s.scanner = scanner }

// scanPicture scans a picture's bytes and answers the refusal itself,
// returning false, when it carries a virus (422) or the scanner does not
// answer (503); nothing is saved then.
func (h *Handler) scanPicture(c *gin.Context, orgID uuid.UUID, raw []byte) bool {
	err := files.ScanBody(c.Request.Context(), h.service.scanner, h.service.db, orgID, virusscan.SourcePicture, pictureName, raw)
	if err != nil {
		httpx.Error(c, err, files.ScannerUnavailableSentence)
		return false
	}
	return true
}
