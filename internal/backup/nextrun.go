package backup

import "time"

// nextRunHorizon bounds how far ahead NextRun looks: schedules that do not run within it show none.
const nextRunHorizon = 32 * 24 * time.Hour

// NextRun returns when the scheduler will next run job, as of now: now itself when it is due
// already, and the zero time when the job is off or will not run within the horizon.
//
// It asks isDue minute by minute, as the scheduler does, so the answer follows every schedule rule
// isDue knows (weekdays, times of day, "every:" intervals) without a second copy of them.
func NextRun(job BackupJob, now time.Time) time.Time {
	if !job.Enabled || len(job.Volumes) == 0 {
		return time.Time{}
	}
	if isDue(job, now) {
		return now
	}
	start := now.Truncate(time.Minute).Add(time.Minute)
	end := now.Add(nextRunHorizon)
	for t := start; !t.After(end); t = t.Add(time.Minute) {
		if isDue(job, t) {
			return t
		}
	}
	return time.Time{}
}
