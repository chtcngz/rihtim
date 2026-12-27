import { onMounted, ref, watch } from "vue";
import { api } from "./api.js";

/** A searched, paged list and the actions on it. query gives the filter's part of the address. */
export function useList(path, query) {
  const size = 20;
  const items = ref([]);
  const total = ref(0);
  const page = ref(0);
  const error = ref("");
  let asked = 0;

  async function load() {
    const mine = ++asked;
    try {
      const got = await api(`${path}?${new URLSearchParams({ ...query(), page: page.value, size })}`);
      if (mine !== asked) return; // a later search has been sent
      items.value = got.items;
      total.value = got.total;
      error.value = "";
    } catch (e) {
      if (mine === asked) error.value = e.message;
    }
  }

  /** Runs an action and reads the list again; false when it failed. */
  async function run(action) {
    try {
      await action();
      await load();
      return true;
    } catch (e) {
      error.value = e.message;
      return false;
    }
  }

  let timer;
  watch(query, () => {
    clearTimeout(timer);
    timer = setTimeout(() => (page.value ? (page.value = 0) : load()), 250);
  });
  watch(page, load);
  onMounted(load);
  return { size, items, total, page, error, load, run };
}
