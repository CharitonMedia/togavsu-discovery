package discovery

// Slice L (reminders): reminders to the client before the client due date, and sets
// started from documents Doc Tender files as discovery. Every firm user may use each
// endpoint; the settings themselves are changed on the core's Modules tab.
func init() { registerRoutes("reminders", (*Server).remindersRoutes) }

func (s *Server) remindersRoutes() []route {
	return []route{
		{Method: "GET", Path: "/api/sets/{id}/reminders", Op: "getSetReminders", Summary: "A set's reminders: the switch, the schedule, the next reminder, why none can go, and every reminder sent with how each channel went", h: s.getSetReminders},
		{Method: "POST", Path: "/api/sets/{id}/reminders", Op: "setSetReminders", In: remindersSwitchInput{}, Require: []string{"reminders_off"}, Summary: "Turn reminders off (reminders_off true) or back on for one set", h: s.setSetReminders},
		{Method: "POST", Path: "/api/reminders/run", Op: "runReminders", Summary: "Run the hourly reminder check now; a reminder already sent for its day never goes again", h: s.runRemindersNow},
		{Method: "GET", Path: "/api/sets/{id}/auto-start", Op: "getSetAutoStart", Summary: "Whether the set was started from a document filed as discovery, and whether staff checked its type", h: s.getAutoStart},
		{Method: "POST", Path: "/api/sets/{id}/type-check", Op: "confirmSetType", In: typeCheckInput{}, Summary: "Confirm the type of a set started from a filed document (type left out keeps the parsed type)", h: s.confirmTypeCheck},
		{Method: "POST", Path: "/api/sets/{id}/auto-start/delete", Op: "deleteAutoStartedSet", Summary: "Delete a set started from a filed document before it goes to the client; its deadlines are waived and the document won't start a set automatically again", h: s.deleteAutoStarted},
	}
}
