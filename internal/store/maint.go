package store

// QuickCheck runs PRAGMA quick_check and returns its first lines joined ("ok" when healthy).
// It only reads, so it is safe on a store opened with OpenReadOnly.
func (s *Store) QuickCheck() (string, error) { return quickCheck(s.db) }
