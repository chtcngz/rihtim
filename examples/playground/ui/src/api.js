// Everything goes to the address the page came from: the gateway decides who answers.
export async function api(path, method = "GET", body) {
  const res = await fetch("/api" + path, {
    method,
    headers: body ? { "Content-Type": "application/json" } : {},
    body: body && JSON.stringify(body),
  });
  if (!res.ok) throw new Error(explain(res.status, method, path));
  const text = await res.text();
  return text ? JSON.parse(text) : null;
}

export function explain(status, method, path) {
  const why = {
    400: "Eksik ya da hatalı bilgi",
    404: "Bulunamadı",
    409: "Şu an yapılamaz: kayıt kullanılıyor, zaten var ya da işlem sürüyor",
    502: "Servis yanıt vermiyor",
    503: "Servis yanıt vermiyor",
    504: "Servis zamanında yanıt vermedi",
  }[status];
  return `${why || "Sunucu hatası"} (${status}, ${method} /api${path})`;
}
