package discovery

// Screen layouts (layouts.go): the JSON endpoints an agent uses to read and change a
// person's arrangement of a Discovery screen, the same changes the setup bar and the
// Customize buttons make. {page} is a layout_pages id; layoutScreens lists them.
func init() { registerRoutes("layouts", (*Server).layoutsRoutes) }

func (s *Server) layoutsRoutes() []route {
	const base = "/api/layouts/{page}"
	// Every change takes an optional Idempotency-Key, passed to the core.
	idem := []string{idempotencyHeader}
	return []route{
		{Method: "GET", Path: base, Op: "getScreenLayout",
			Summary: "The viewer's arrangement of a Discovery screen: panels in order with column and hidden, saved setups, reset choices. page: home, matter, start, set, review or library", h: s.getScreenLayout},
		{Method: "POST", Path: base + "/panels/{panel}/{op}", Headers: idem, Op: "changeScreenLayoutPanel", In: layoutPanelInput{},
			Summary: "Move or hide one panel for the viewer. op: hide, show, up, down, side or main; past is the shown panel it moves past (optional)", h: s.changeScreenLayoutPanel},
		{Method: "POST", Path: base + "/setups", Headers: idem, Op: "saveScreenLayoutSetup", In: layoutSaveInput{}, Require: []string{"name"},
			Summary: "Save the viewer's arrangement as a named setup; default makes it the viewer's default", h: s.saveScreenLayoutSetup},
		{Method: "POST", Path: base + "/setups/{setup_id}/apply", Headers: idem, Op: "applyScreenLayoutSetup",
			Summary: "Open one of the viewer's saved setups, or the standard layout with setup_id 00000000-0000-0000-0000-000000000000 (also listed in reset_options)", h: s.applyScreenLayoutSetup},
		{Method: "POST", Path: base + "/setups/{setup_id}/default", Headers: idem, Op: "defaultScreenLayoutSetup",
			Summary: "Make a saved setup the viewer's default and open it", h: s.defaultScreenLayoutSetup},
		{Method: "POST", Path: base + "/setups/{setup_id}/rename", Headers: idem, Op: "renameScreenLayoutSetup", In: layoutRenameInput{}, Require: []string{"name"},
			Summary: "Rename one of the viewer's saved setups", h: s.renameScreenLayoutSetup},
		{Method: "POST", Path: base + "/setups/{setup_id}/overwrite", Headers: idem, Op: "overwriteScreenLayoutSetup",
			Summary: "Replace a saved setup with the viewer's current arrangement", h: s.overwriteScreenLayoutSetup},
		{Method: "DELETE", Path: base + "/setups/{setup_id}", Headers: idem, Op: "deleteScreenLayoutSetup",
			Summary: "Delete one of the viewer's saved setups", h: s.deleteScreenLayoutSetup},
		{Method: "POST", Path: base + "/reset", Headers: idem, Op: "resetScreenLayout", In: layoutResetInput{},
			Summary: "Restore a setup exactly as saved: setup_id, or with none the viewer's default setup, else the standard layout", h: s.resetScreenLayout},
		{Method: "POST", Path: base + "/role-layout", Headers: idem, Op: "setScreenRoleLayout", In: layoutRoleInput{}, Require: []string{"role"},
			Summary: "Save the viewer's current arrangement as the layout a role starts from; the core lets only admins do this", h: s.setScreenRoleLayout},
	}
}
