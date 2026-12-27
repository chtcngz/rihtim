import axios from "axios";
import { useState } from "react";
import { createRoot } from "react-dom/client";
import { Musteri } from "./Musteri.jsx";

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

function Yonetim() {
  const [secili, sec] = useState(null);
  return (
    <>
      <h1>Yönetim</h1>
      {siparisler.map((s) => <button key={s.no} data-siparis={s.no} onClick={() => sec(s)}>Sipariş {s.no}</button>)}
      <button id="rapor" onClick={rapor}>Rapor</button>
      <button id="ayarlar" onClick={async () => ayarlar()}>Ayarlar</button>
      {secili && <Musteri siparis={secili} />}
    </>
  );
}

createRoot(document.getElementById("root")).render(<Yonetim />);
