<script>
  import { api } from "./api.js";

  let { onDone } = $props();

  let token = $state("");
  let username = $state("admin");
  let password = $state("");
  let confirm = $state("");
  let error = $state("");
  let busy = $state(false);

  async function submit(event) {
    event.preventDefault();
    if (password !== confirm) {
      error = "passwords do not match";
      return;
    }
    if (password.length < 10) {
      error = "use at least 10 characters";
      return;
    }
    busy = true;
    error = "";
    try {
      const data = await api.setup({
        token: token.trim(),
        username: username.trim(),
        password,
      });
      onDone(data);
    } catch (err) {
      error = err.message || "could not finish setup";
    } finally {
      busy = false;
    }
  }
</script>

<div class="mx-auto flex min-h-screen w-full max-w-lg flex-col justify-center px-4 py-10">
  <div class="mb-6 flex items-center gap-2.5">
    <span class="relative inline-flex h-5 w-5 items-center justify-center">
      <span class="absolute inset-0 rounded-full border-2 border-emerald-400 shadow-[0_0_16px_rgba(77,216,176,0.35)]"></span>
      <span class="h-2 w-2 rounded-full bg-emerald-400"></span>
    </span>
    <span class="font-mono text-lg font-semibold tracking-wide text-slate-100">tocsin</span>
  </div>

  <div class="rounded-2xl border border-slate-800 bg-slate-900/50 p-6">
    <div class="flex items-center gap-2">
      <h1 class="text-xl font-semibold text-slate-100">Create the administrator</h1>
      <span class="rounded-full border border-amber-500/40 bg-amber-500/10 px-2 py-0.5 font-mono text-[10px] uppercase tracking-wider text-amber-300">
        first run
      </span>
    </div>
    <p class="mt-2 text-sm text-slate-500">
      Find the one-time token in the hub journal, for example:
    </p>
    <pre class="mt-2 overflow-x-auto rounded-lg border border-slate-800 bg-slate-950/80 px-3 py-2 font-mono text-[11px] text-emerald-300">journalctl -u tocsin | grep "setup token"</pre>

    <form class="mt-5 space-y-4" onsubmit={submit}>
      <label class="block">
        <span class="text-[11px] uppercase tracking-wider text-slate-500">setup token</span>
        <input
          bind:value={token}
          type="text"
          autocomplete="off"
          spellcheck="false"
          required
          placeholder="setup_…"
          class="mt-1 w-full rounded-lg border border-slate-800 bg-slate-950/70 px-3 py-2 font-mono text-sm text-slate-200 outline-none focus:border-emerald-500/50"
        />
      </label>

      <label class="block">
        <span class="text-[11px] uppercase tracking-wider text-slate-500">username</span>
        <input
          bind:value={username}
          type="text"
          autocomplete="username"
          autocapitalize="none"
          spellcheck="false"
          required
          class="mt-1 w-full rounded-lg border border-slate-800 bg-slate-950/70 px-3 py-2 font-mono text-sm text-slate-200 outline-none focus:border-emerald-500/50"
        />
      </label>

      <div class="grid gap-4 sm:grid-cols-2">
        <label class="block">
          <span class="text-[11px] uppercase tracking-wider text-slate-500">password</span>
          <input
            bind:value={password}
            type="password"
            autocomplete="new-password"
            required
            class="mt-1 w-full rounded-lg border border-slate-800 bg-slate-950/70 px-3 py-2 text-sm text-slate-200 outline-none focus:border-emerald-500/50"
          />
        </label>
        <label class="block">
          <span class="text-[11px] uppercase tracking-wider text-slate-500">confirm</span>
          <input
            bind:value={confirm}
            type="password"
            autocomplete="new-password"
            required
            class="mt-1 w-full rounded-lg border border-slate-800 bg-slate-950/70 px-3 py-2 text-sm text-slate-200 outline-none focus:border-emerald-500/50"
          />
        </label>
      </div>
      <p class="text-[11px] text-slate-500">At least 10 characters. Argon2id is used at rest.</p>

      {#if error}
        <div class="rounded-lg border border-rose-500/40 bg-rose-500/10 px-3 py-2 text-sm text-rose-300">
          {error}
        </div>
      {/if}

      <button
        type="submit"
        disabled={busy}
        class="w-full rounded-lg bg-emerald-500/15 px-3 py-2 text-sm font-medium text-emerald-300 ring-1 ring-inset ring-emerald-500/30 transition hover:bg-emerald-500/20 disabled:opacity-50"
      >
        {busy ? "creating…" : "create administrator"}
      </button>
    </form>
  </div>
</div>
