import { reactive } from "vue";

export const sepet = reactive([]);
const ANAHTAR = "gizli-deger";
export function ekle(urun) {
  sepet.push({ ad: urun.ad, tutar: urun.fiyat.toFixed(2) }); // fault: a product may have no price
}

export async function ode() {
  // fault: works only on the computer of whoever wrote it
  const yanit = await fetch(`http://localhost:9/odeme?anahtar=${ANAHTAR}`, { method: "POST", body: JSON.stringify(sepet) });
  return yanit.json();
}
