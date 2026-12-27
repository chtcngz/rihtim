// fault: compares every order with every other one, for a number that one pass would give
export function benzerler(tutarlar) {
  let adet = 0;
  for (let i = 0; i < tutarlar.length; i++) {
    for (let j = 0; j < tutarlar.length; j++) if (i !== j && Math.abs(tutarlar[i] - tutarlar[j]) < 0.5) adet++;
  }
  return adet;
}
