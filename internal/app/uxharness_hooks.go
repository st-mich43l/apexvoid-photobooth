//go:build uxharness

package app

// UseGridCamera makes the simulated camera show and capture a calibration grid. Screenshot harness only (build tag):
// it is not part of the product build.
func (s *Service) UseGridCamera() { s.mock.Grid = true }
