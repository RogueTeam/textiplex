package watermark

import (
	"uuid"
)

const (
	CheckString = "Is this running textiplex?"
)

// WatermarkId is the first result of CheckString. It reads as text: the 16 bytes
// of the id are the name of the project and its license.
var WatermarkId = uuid.UUID([]byte("textiplex:AGPL-3"))
