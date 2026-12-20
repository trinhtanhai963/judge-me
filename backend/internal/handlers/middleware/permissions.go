package middleware

import (
	"github.com/gofiber/fiber/v2"
	"vnoj-refresh/internal/services"
)

// PermissionMiddleware provides resource-level access control.
type PermissionMiddleware struct {
	perms *services.PermissionService
}

func NewPermissionMiddleware(perms *services.PermissionService) *PermissionMiddleware {
	return &PermissionMiddleware{perms: perms}
}

// RequireProblemEditor returns middleware that checks if the authenticated user
// is a problem editor (author/curator) for the problem identified by the :code URL param.
// Staff/superusers bypass this check.
func (pm *PermissionMiddleware) RequireProblemEditor() fiber.Handler {
	return func(c *fiber.Ctx) error {
		userID := UserID(c)
		if userID == 0 {
			return fiber.NewError(fiber.StatusUnauthorized, "authentication required")
		}
		if IsStaff(c) {
			return c.Next()
		}
		// Get problem code from URL
		code := c.Params("code")
		if code == "" {
			return c.Next() // no code in URL, skip
		}
		// Look up problem ID by code
		problemID, err := pm.perms.GetProblemIDByCode(c.Context(), code)
		if err != nil {
			return fiber.NewError(fiber.StatusNotFound, "problem not found")
		}
		ok, err := pm.perms.IsProblemEditable(c.Context(), problemID, userID, false)
		if err != nil || !ok {
			return fiber.NewError(fiber.StatusForbidden, "problem editor access required")
		}
		return c.Next()
	}
}
