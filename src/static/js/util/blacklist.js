export function addressOf(from) {
  const raw = String(from || "").trim();
  const match = raw.match(/<([^>]+)>/);
  return (match ? match[1] : raw).trim().toLowerCase();
}

export function domainOf(from) {
  const address = addressOf(from);
  const at = address.lastIndexOf("@");
  return at >= 0 ? address.slice(at + 1) : "";
}

export function matchesEntry(message, entry) {
  const value = String(entry.value || "").toLowerCase();
  if (!value) return false;
  if (entry.kind === "sender") {
    return addressOf(message.from) === value;
  }
  if (entry.kind === "domain") {
    const host = domainOf(message.from);
    return host === value || host.endsWith("." + value);
  }
  if (entry.kind === "subject") {
    return String(message.subject || "").toLowerCase().includes(value);
  }
  return false;
}
