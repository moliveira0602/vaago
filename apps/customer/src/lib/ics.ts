function toIcsUtc(iso: string): string {
  const d = new Date(iso);
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${d.getUTCFullYear()}${pad(d.getUTCMonth() + 1)}${pad(d.getUTCDate())}T${pad(d.getUTCHours())}${pad(d.getUTCMinutes())}${pad(d.getUTCSeconds())}Z`;
}

export function buildBookingIcs(params: {
  referenceCode: string;
  barbershopName: string;
  serviceSummary: string;
  professionalName: string;
  startsAtIso: string;
  endsAtIso: string;
  location?: string;
}): string {
  const now = toIcsUtc(new Date().toISOString());
  const start = toIcsUtc(params.startsAtIso);
  const end = toIcsUtc(params.endsAtIso);
  const summary = `${params.serviceSummary} — ${params.barbershopName}`;
  const description = `Profissional: ${params.professionalName}\\nReferência: ${params.referenceCode}`;

  return [
    "BEGIN:VCALENDAR",
    "VERSION:2.0",
    "PRODID:-//Vaago//Customer PWA//PT",
    "CALSCALE:GREGORIAN",
    "METHOD:PUBLISH",
    "BEGIN:VEVENT",
    `UID:${params.referenceCode}@barbearias`,
    `DTSTAMP:${now}`,
    `DTSTART:${start}`,
    `DTEND:${end}`,
    `SUMMARY:${summary}`,
    `DESCRIPTION:${description}`,
    params.location ? `LOCATION:${params.location}` : "",
    "BEGIN:VALARM",
    "TRIGGER:-PT60M",
    "ACTION:DISPLAY",
    `DESCRIPTION:Lembrete: ${summary}`,
    "END:VALARM",
    "END:VEVENT",
    "END:VCALENDAR",
  ]
    .filter(Boolean)
    .join("\r\n");
}

export function downloadBookingIcs(params: Parameters<typeof buildBookingIcs>[0]) {
  const content = buildBookingIcs(params);
  const blob = new Blob([content], { type: "text/calendar;charset=utf-8" });
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = `marcacao-${params.referenceCode}.ics`;
  document.body.appendChild(a);
  a.click();
  a.remove();
  URL.revokeObjectURL(url);
}
