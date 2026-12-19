package discovery

// How a build slice adds routes.
//
// Each slice keeps its routes in one file, routes_<slice>.go, and registers them
// from init():
//
//	func init() { registerRoutes("<slice>", (*Server).<slice>Routes) }
//
//	func (s *Server) <slice>Routes() []route {
//		return []route{
//			{Method: "GET", Path: "/<page>", Summary: "...", Page: true, h: s.<page>Page},
//			{Method: "POST", Path: "/api/<thing>", Op: "<uniqueOperationId>", In: <input>{}, Summary: "...", h: s.<handler>},
//		}
//	}
//
// routes() joins every group in name order and wraps each route in its guard (firm,
// admin or client) in one place, so a slice never wires guards itself. Every route under
// /api/ that isn't a page lands in /api/openapi.json with its operationId; operationIds
// must be unique across all groups (TestRouteGroupsOperationIDsUnique), and a method and
// path pair may be registered once (TestRouteGroupsPathsUnique). Don't edit another
// slice's routes_<slice>.go or the core table in routes.go; docs/build-slices.md lists
// which files each slice owns.
//
// The foundation group has no routes. It stays registered so the example
// above matches a real file.
func init() { registerRoutes("foundation", (*Server).foundationRoutes) }

func (s *Server) foundationRoutes() []route { return nil }
