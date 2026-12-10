<script lang="ts">
  import { onMount } from "svelte";
  import { ApiError, request } from "./lib/api";
  import Login from "./lib/components/Login.svelte";
  import Shell from "./lib/components/Shell.svelte";

  let version = $state<string | null>(null);
  let checking = $state(true);
  let error = $state("");

  async function probe() {
    checking = true;
    error = "";
    try {
      version = (await request<{ version: string }>("session")).version;
    } catch (e) {
      version = null;
      if (!(e instanceof ApiError && e.status === 401)) error = String(e);
    } finally { checking = false; }
  }

  async function logout() {
    try {
      await request("logout", "POST");
      version = null;
    } catch (e) { error = String(e); }
  }

  onMount(() => {
    const expire = () => { version = null; error = ""; };
    window.addEventListener("sessionexpired", expire);
    void probe();
    return () => window.removeEventListener("sessionexpired", expire);
  });
</script>

{#if error}
  <div class="auth-stage"><div class="auth-card stack" role="alert">
    <div class="callout err">{error}</div>
    <button class="btn" onclick={probe}>Повторить подключение</button>
  </div></div>
{:else if checking}
  <div class="auth-stage"><span class="btn-spinner" aria-label="Подключение"></span></div>
{:else if version !== null}
  <Shell {version} onLogout={logout} />
{:else}
  <Login onLoggedIn={probe} />
{/if}
