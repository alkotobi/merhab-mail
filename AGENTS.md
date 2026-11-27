# AGENTS.md — merhab_mail

Read this before reporting any mail.

## Mail representation (required)

Every mail presented to the user must include, in this order:

1. **Sender** — display name and email address.
2. **Sent** — exact date and time from the message.
3. **Briefing** — what the mail says, why it matters, and the action it asks for (if any).
4. **Attachments** — file names/count, or explicitly "None".

## Ground rules

- Use `mailcli` for every mail action; never answer from the app snapshot or stale memory.
- Never print passwords, tokens, keyring values, configs with secrets, or raw credential files.
- Keep briefings factual and concise; do not invent urgency or details that are not in the mail.
- When ranking importance, prioritize money movement, banking/payment changes, legal or customs deadlines, security alerts, and direct customer requests.
