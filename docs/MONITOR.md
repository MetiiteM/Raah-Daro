# Monitor

Open **Monitor** in the web panel to inspect recent activity. The page works with read-only access.

- **Events** shows up to 256 recent entries from the daemon's in-memory path event buffer. Restarting the daemon clears this history.
- **Service log** shows the latest 100 entries returned by the log API. The two sources have separate histories.

The newest records appear first. Times use the browser's local timezone. Search matches displayed text, including component names, path IDs and messages. The ERROR filter includes critical and fatal entries. The count describes the retrieved snapshot before filtering.

The visible page requests a snapshot every ten seconds. Pause stops automatic refresh. A request already in progress may finish. Refresh works while paused. Leaving Monitor stops polling and discards the displayed records.

If a refresh fails, the previous snapshot remains visible with an error indicator. Changing the source clears the old snapshot. Use **Doctor** to check current health and review warnings before sharing a masked report. Treat raw activity as private because it may include addresses or node identifiers.
