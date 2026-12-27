import axios from "axios";
import { useState } from "react";
import { createRoot } from "react-dom/client";
import { Musteri } from "./Musteri.jsx"; import { benzerler } from "./hesap.js";

const siparisler = [
  { no: 1, musteri: { ad: "Deniz" } },
  { no: 2 },
];

async function rapor() {
  const { data } = await axios.get("/api/rapor", { params: { ay: 12 } }); // fault: the api has no such address
  return data;
}

function ayarlar() {
  return JSON.parse(localStorage.getItem("ayarlar") ?? "<yok>"); // fault: nothing is stored on the first visit
}

const tutarlar = Array.from({ length: 30000 }, (_, i) => (i * 7919) % 5000);

async function gunluk() {
  return (await fetch("/api/cgi-bin/gunluk")).json(); // fault: the api takes a second for it
}

function Yonetim() {
  const [adet, say] = useState(0);
  const [hepsi, goster] = useState(false);
  const [secili, sec] = useState(null);
  return (
    <>
      <h1>Yönetim</h1>
      {siparisler.map((s) => <button key={s.no} data-siparis={s.no} onClick={() => sec(s)}>Sipariş {s.no}</button>)}
      <button id="rapor" onClick={rapor}>Rapor</button>
      <button id="ayarlar" onClick={async () => ayarlar()}>Ayarlar</button>
      <button id="gunluk" onClick={gunluk}>Günlük</button>
      <button id="satis" onClick={() => fetch("/rapor/satis?ay=12") /* fault: a query that takes 1.5 s */}>Satışlar</button>
      <button id="benzer" onClick={() => say(benzerler(tutarlar))}>Benzer siparişler {adet}</button>
      <button id="hepsi" onClick={() => goster(true)}>Hepsi</button>
      {hepsi && [1, 2, 3, 4, 5, 6].map((n) => tutarlar.map((t, i) => <span key={n + "-" + i}>{t} </span>)) /* fault: 180,000 at once */}
      {secili && <Musteri siparis={secili} />}
    </>
  );
}

createRoot(document.getElementById("root")).render(<Yonetim />);
