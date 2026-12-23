package httpapi

import (
	"github.com/alesplll/grask/services/gateway/internal/service"
	"net/http"
)

// Unit tests exercise routing independently from the authenticated HTTP entry point.
func NewHandler(objects service.ObjectService) http.Handler { return newHandler(objects, 5<<30) }
