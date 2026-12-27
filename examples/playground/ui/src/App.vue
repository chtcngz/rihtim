<script setup>
import { onMounted, onUnmounted, ref } from "vue";
import { useRouter } from "vue-router";
import { api } from "./api.js";

const links = useRouter().options.routes.filter((r) => r.meta);
const dev = import.meta.env.DEV;
const backends = ref(null);
let timer;

// Which copy of each service answers: in Docker the host is the container's id, in the IDE your computer's name.
async function look() {
  try {
    backends.value = await api("/orders/whoami");
  } catch {
    backends.value = null;
  }
}
onMounted(() => {
  look();
  timer = setInterval(look, 5000);
});
onUnmounted(() => clearInterval(timer));
</script>

<template>
  <header>
    <strong>Deneme Mağazası</strong>
    <nav>
      <RouterLink v-for="l in links" :key="l.path" :to="l.path">{{ l.meta.title }}</RouterLink>
      <a href="/mail/" target="_blank" rel="noopener">E-postalar</a>
    </nav>
  </header>
  <p class="who" id="who">
    <span>Arayüz: <b id="who-ui">{{ dev ? "IDE (Vite)" : "Docker (nginx)" }}</b></span>
    <span>order-service: <b id="who-order">{{ backends?.host || "yanıt yok" }}</b></span>
    <span>catalog-service: <b id="who-catalog">{{ backends?.catalog?.host || "yanıt yok" }}</b></span>
  </p>
  <main><RouterView /></main>
</template>
