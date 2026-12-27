const lira = new Intl.NumberFormat("tr-TR", { style: "currency", currency: "TRY" });
const plain = new Intl.NumberFormat("tr-TR");
const when = new Intl.DateTimeFormat("tr-TR", { dateStyle: "short", timeStyle: "medium" });

export const money = (n) => lira.format(n ?? 0);
export const number = (n) => plain.format(n ?? 0);
export const time = (t) => (t ? when.format(new Date(t)) : "–");

export const STATUS = {
  new: "Yeni", paid: "Ödendi", packed: "Hazırlanıyor", shipped: "Kargoda", delivered: "Teslim edildi",
  cancelled: "İptal", returned: "İade",
};
export const SHIPMENT = { preparing: "Hazırlanıyor", on_the_way: "Yolda", delivered: "Teslim edildi" };
export const METHOD = { card: "Kart", transfer: "Havale", wallet: "Cüzdan", cash_on_delivery: "Kapıda ödeme" };
export const canCancel = (status) => ["new", "paid", "packed"].includes(status);
export const pages = (total, size) => Math.max(1, Math.ceil(total / size));
