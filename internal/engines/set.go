package engines

// Set holds a Manager for each project, all under one directory. Each has
// its own install job, so llama.cpp can be updated while an image server is
// being installed.
type Set struct {
	managers []*Manager
}

// NewSet makes a Manager for each of Projects under dir.
func NewSet(dir string) (*Set, error) {
	s := &Set{}
	for _, p := range Projects {
		m, err := New(dir, NewReleases(p))
		if err != nil {
			return nil, err
		}
		s.managers = append(s.managers, m)
	}
	return s, nil
}

// SetOf makes a Set of managers made elsewhere, such as in tests.
func SetOf(managers ...*Manager) *Set {
	return &Set{managers: managers}
}

// Managers are the set's, in the order of Projects.
func (s *Set) Managers() []*Manager { return s.managers }

// Get returns the manager of a project, or nil.
func (s *Set) Get(project string) *Manager {
	for _, m := range s.managers {
		if m.project.Key == project {
			return m
		}
	}
	return nil
}

// Dir is the directory builds are installed under.
func (s *Set) Dir() string {
	if len(s.managers) == 0 {
		return ""
	}
	return s.managers[0].Dir()
}

// SetLogf sends what the managers log to logf.
func (s *Set) SetLogf(logf func(format string, args ...any)) {
	for _, m := range s.managers {
		m.Logf = logf
	}
}

// Close stops running installs and waits for them to clean up.
func (s *Set) Close() {
	for _, m := range s.managers {
		m.Close()
	}
}
