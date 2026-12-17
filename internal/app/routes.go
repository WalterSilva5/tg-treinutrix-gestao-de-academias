package app

import (
	"net/http"
)

// dispatch tenta as famílias de rotas implementadas no port Go.
// Retorna (handled, erro). Rotas ainda não portadas caem no 404 do route.
func (a *App) dispatch(w http.ResponseWriter, r *http.Request, u interface{}, user *userCtx) (bool, error) {
	method := r.Method
	path := r.URL.Path

	if handled, err := a.handleAuthRoutes(w, r, method, path, user); handled || err != nil {
		return handled, err
	}
	if handled, err := a.handlePersonRoutes(w, r, user, method, path); handled || err != nil {
		return handled, err
	}
	if handled, err := a.handleFinanceRoutes(w, r, user, method, path); handled || err != nil {
		return handled, err
	}
	if handled, err := a.handleClassRoutes(w, r, user, method, path); handled || err != nil {
		return handled, err
	}
	if handled, err := a.handleSocialRoutes(w, r, user, method, path); handled || err != nil {
		return handled, err
	}
	if handled, err := a.handleReportRoutes(w, r, user, method, path); handled || err != nil {
		return handled, err
	}
	if handled, err := a.handleFacialRoutes(w, r, user, method, path); handled || err != nil {
		return handled, err
	}
	if handled, err := a.handleDiscoveryRoutes(w, r, user, method, path); handled || err != nil {
		return handled, err
	}
	if handled, err := a.handleAccessRoutes(w, r, user, method, path); handled || err != nil {
		return handled, err
	}
	if handled, err := a.handleOpsRoutes(w, r, user, method, path); handled || err != nil {
		return handled, err
	}
	return false, nil
}
