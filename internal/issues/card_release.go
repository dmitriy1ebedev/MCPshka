package issues

import "errors"

// MarkCardInstalled pins a verified card release atomically. A retry can
// observe an already accepted card without changing its status or history.
func (s *Store) MarkCardInstalled(id, commit, version, actor string) error {
	if !commitRe.MatchString(commit) || !releaseRe.MatchString(version) {
		return errors.New("invalid card release pins")
	}
	return s.change(func(all map[string]*Issue) error {
		i, ok := all[id]
		if !ok {
			return ErrNotFound
		}
		if i.Commit == commit && i.Release == version && (i.Status == Fixed || i.Status == Closed) {
			return nil
		}
		if i.Status != Open && i.Status != InProgress {
			return errors.New("card status changed before release bookkeeping")
		}
		i.Commit, i.Release = commit, version
		if err := transition(i, Fixed, ""); err != nil {
			return err
		}
		i.event(s.now().UTC(), actor, i.Status+"→"+Fixed, "release "+version+" commit "+shortCommit(commit))
		i.Status = Fixed
		return nil
	})
}
