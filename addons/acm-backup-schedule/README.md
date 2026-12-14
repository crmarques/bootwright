# acm-backup-schedule

Schedule management state backups on the active ACM hub.

Select only the active hub. Choose a five-field numeric cron schedule
and a retention period in hours. ACM owns the Velero schedules. A
collision requires investigating the other writer before proceeding.
Enabled means scheduling has started. Check completed backups and their
age before relying on them. Suspend the writer before changing authority
or withdrawing the binding. Retain the independent backup store.
