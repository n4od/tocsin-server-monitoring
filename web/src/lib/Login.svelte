<script>
  import { api } from "./api.js";

  let { onDone } = $props();

  let username = $state("");
  let password = $state("");
  let totp = $state("");
  let mfa = $state(false);
  let error = $state("");
  let busy = $state(false);

  async function submit(event) {
    event.preventDefault();
    if (busy) return;
    busy = true;
    error = "";
    try {
      const data = await api.login({
        username: username.trim(),
        password,
        totp: totp.trim(),
      });
      onDone(data);
    } catch (err) {
      if (err.body?.mfa_required) {
        mfa = true;
        error = "";
      } else {
        error = err.message || "could not sign in";
      }
    } finally {
      busy = false;
    }
  }
</script>

<div class="mx-auto flex min-h-screen w-full max-w-md flex-col justify-center px-4 py-10">
  <div class="mb-6 flex items-center gap-2.5">
    <span class="relative inline-flex h-5 w-5 items-center justify-center">
      <span class="absolute inset-0 rounded-full border-2 border-emerald-400 shadow-[0_0_16px_rgba(77,216,176,0.35)]"></span>
      <span class="h-2 w-2 rounded-full bg-emerald-400"></span>
    </span>
    <span class="font-mono text-lg font-semibold tracking-wide text-slate-100">tocsin</span>
  </div>

  <div class="rounded-2xl border border-slate-800 bg-slate-900/50 p-6">
    <h1 class="text-xl font-semibold text-slate-100">Sign in</h1>
    <p class="mt-1 text-sm text-slate-500">Use the administrator account for this hub.</p>

    <form class="mt-5 space-y-4" onsubmit={submit}>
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

      <label class="block">
        <span class="text-[11px] uppercase tracking-wider text-slate-500">password</span>
        <input
          bind:value={password}
          type="password"
          autocomplete="current-password"
          required
          class="mt-1 w-full rounded-lg border border-slate-800 bg-slate-950/70 px-3 py-2 text-sm text-slate-200 outline-none focus:border-emerald-500/50"
        />
      </label>

      {#if mfa}
        <label class="block">
          <span class="text-[11px] uppercase tracking-wider text-slate-500">authenticator code</span>
          <input
            bind:value={totp}
            type="text"
            inputmode="numeric"
            autocomplete="one-time-code"
            pattern="[0-9]{6}"
            maxlength="6"
            required
            class="mt-1 w-full rounded-lg border border-slate-800 bg-slate-950/70 px-3 py-2 font-mono text-lg tracking-[0.35em] text-slate-200 outline-none focus:border-emerald-500/50"
          />
        </label>
      {/if}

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
        {busy ? "signing in…" : mfa ? "verify code" : "sign in"}
      </button>
    </form>
  </div>

  <p class="mt-4 text-center text-xs text-slate-600">
    First run? Use the one-time setup token printed in the hub's journal.
  </p>
</div>
