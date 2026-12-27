export function Musteri({ siparis }) {
  return <p>Müşteri: {siparis.musteri.ad}</p>; // fault: an order may have no customer
}
