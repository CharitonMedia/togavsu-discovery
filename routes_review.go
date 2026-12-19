package discovery

// Firm review (slice E): the review page and the endpoints it adds. The review actions
// build 1 already had (updateQuestionReview, saveFirmAnswer, addPrivilegeClaim,
// deletePrivilegeClaim, getAnswerHistory, markReviewDone, attorneyApproveSet) stay in the
// core table; the POST forms below call the same code so a page form, which can only
// post, reaches them too.
func init() { registerRoutes("review", (*Server).reviewRoutes) }

func (s *Server) reviewRoutes() []route {
	return []route{
		{Method: "GET", Path: "/sets/{id}/review", Summary: "Firm review of a set", Page: true, h: s.reviewPage},

		{Method: "GET", Path: "/api/sets/{id}/review", Op: "getReviewQueue", Query: []string{"filter"},
			Summary: "The review list: each request with its status and flags (needs attention, come back, objected, privileged), the counts per filter, and where review stands. filter: all, attention, come_back, unanswered, objected", h: s.reviewQueueAPI},
		{Method: "GET", Path: "/api/sets/{id}/questions/{qid}/review", Op: "getQuestionReview", Query: []string{"filter"},
			Summary: "One request's full review: the client's answer and files, answer history and firm answer versions with word diffs, privilege claims, the objection library filled in for this request, and the previous and next request in the filter", h: s.questionReviewAPI},
		{Method: "GET", Path: "/api/sets/{id}/questions/{qid}/diff", Op: "getAnswerDiff", Query: []string{"of", "from", "to"},
			Summary: "Word diff between two versions of a request's answer: of=client (default) or firm; from and to are version numbers, to defaults to the newest and from to the one before", h: s.answerDiffAPI},
		{Method: "POST", Path: "/api/sets/{id}/questions/{qid}/review", Op: "saveQuestionReview", In: reviewQuestionInput{},
			Summary: "Save review fields from a form or JSON: notes, come_back, objection_text, objection_key (replaces with the library text), or library_key with add_objection to add a library objection after the current text", h: s.saveQuestionReview},
		{Method: "POST", Path: "/api/sets/{id}/questions/{qid}/firm-answer", Op: "postFirmAnswer", In: postFirmAnswerInput{},
			Summary: "Save a new firm answer version from a form or JSON; a save that matches the newest version writes nothing", h: s.postFirmAnswer},
		{Method: "POST", Path: "/api/sets/{id}/questions/{qid}/privilege/{pid}/remove", Op: "removePrivilegeClaim",
			Summary: "Remove a privilege claim (the form version of deletePrivilegeClaim)", h: s.deletePrivilege},
	}
}
