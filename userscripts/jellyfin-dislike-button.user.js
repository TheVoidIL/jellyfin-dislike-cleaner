// ==UserScript==
// @name         Jellyfin Dislike Button (jellyfin-dislike-cleaner)
// @namespace    https://github.com/TheVoidIL/jellyfin-dislike-cleaner
// @version      1.0.0
// @description  Adds a visible thumbs-down dislike toggle next to Jellyfin's favorite/rating buttons using UserData.Likes=false.
// @match        http://*/*
// @match        https://*/*
// @grant        none
// ==/UserScript==

// Tip: Narrow @match above in your userscript manager to your Jellyfin origin (e.g. https://jellyfin.example.local/*).
// The script exits immediately if no Jellyfin credentials/rating controls exist on the page.

(function () {
  "use strict";

  if (!localStorage.getItem("jellyfin_credentials") && !document.querySelector('meta[name="application-name"][content="Jellyfin"]')) return;
  if (window.__jdcDislikeLoaded) return;
  window.__jdcDislikeLoaded = true;

  const STYLE_ID = "jdc-dislike-style";
  const BTN_CLASS = "jdc-dislike-btn";
  const DISLIKED_CLASS = "jdc-disliked";
  const LOADING_CLASS = "jdc-loading";
  const TOAST_ID = "jdc-dislike-toast";

  let toastTimer = null;
  let syncScheduled = false;

  function ensureStyles() {
    if (document.getElementById(STYLE_ID)) return;
    const style = document.createElement("style");
    style.id = STYLE_ID;
    style.textContent = `
      .${BTN_CLASS} {
        transition: color 150ms ease, transform 150ms ease, opacity 150ms ease;
      }
      .${BTN_CLASS}.${DISLIKED_CLASS},
      .${BTN_CLASS}.${DISLIKED_CLASS} .material-icons {
        color: #ff4d4f !important;
      }
      .${BTN_CLASS}.${DISLIKED_CLASS}:hover,
      .${BTN_CLASS}.${DISLIKED_CLASS}:hover .material-icons {
        color: #ff7875 !important;
      }
      .${BTN_CLASS}.${LOADING_CLASS} {
        opacity: 0.5 !important;
        pointer-events: none;
      }
      #${TOAST_ID} {
        position: fixed;
        bottom: 24px;
        left: 50%;
        transform: translateX(-50%) translateY(12px);
        background: rgba(20, 20, 24, 0.94);
        color: #f5f5f7;
        border: 1px solid rgba(255, 255, 255, 0.14);
        border-radius: 999px;
        padding: 10px 18px;
        font-size: 14px;
        font-weight: 500;
        z-index: 999999;
        opacity: 0;
        pointer-events: none;
        transition: opacity 180ms ease, transform 180ms ease;
        box-shadow: 0 8px 24px rgba(0, 0, 0, 0.45);
      }
      #${TOAST_ID}.jdc-toast-visible {
        opacity: 1;
        transform: translateX(-50%) translateY(0);
      }
      #${TOAST_ID}.jdc-toast-error {
        border-color: rgba(255, 77, 79, 0.65);
        color: #ffb3b3;
      }
    `;
    (document.head || document.documentElement).appendChild(style);
  }

  function showToast(message, isError) {
    let toast = document.getElementById(TOAST_ID);
    if (!toast) {
      toast = document.createElement("div");
      toast.id = TOAST_ID;
      document.body.appendChild(toast);
    }
    toast.textContent = message;
    toast.classList.toggle("jdc-toast-error", Boolean(isError));
    toast.classList.add("jdc-toast-visible");
    if (toastTimer) clearTimeout(toastTimer);
    toastTimer = setTimeout(() => {
      toast.classList.remove("jdc-toast-visible");
    }, 3200);
  }

  function getAuthContext(serverId) {
    try {
      const cm = window.connectionManager;
      if (cm && typeof cm.getApiClient === "function") {
        const client = serverId ? cm.getApiClient(serverId) : cm.currentApiClient && cm.currentApiClient();
        if (client && typeof client.accessToken === "function" && typeof client.getCurrentUserId === "function") {
          const token = client.accessToken();
          const userId = client.getCurrentUserId();
          if (token && userId) {
            return { token, userId, baseUrl: "" };
          }
        }
      }
    } catch (_) {
      // Fall back to localStorage jellyfin_credentials.
    }

    try {
      const raw = localStorage.getItem("jellyfin_credentials");
      if (!raw) return null;
      const parsed = JSON.parse(raw);
      const servers = Array.isArray(parsed.Servers) ? parsed.Servers : [];
      const srv = (serverId && servers.find((s) => s.Id === serverId)) || servers[0];
      if (!srv || !srv.AccessToken || !srv.UserId) return null;
      return {
        token: srv.AccessToken,
        userId: srv.UserId,
        baseUrl: "",
      };
    } catch (_) {
      return null;
    }
  }

  async function setDislikeState(itemId, serverId, shouldDislike) {
    const auth = getAuthContext(serverId);
    if (!auth) {
      throw new Error("Could not read active Jellyfin session credentials");
    }
    const qs = new URLSearchParams({ userId: auth.userId });
    let method = "DELETE";
    if (shouldDislike) {
      qs.set("likes", "false");
      method = "POST";
    }
    const url = `${auth.baseUrl}/UserItems/${encodeURIComponent(itemId)}/Rating?${qs.toString()}`;
    const resp = await fetch(url, {
      method,
      headers: {
        "X-Emby-Token": auth.token,
        Accept: "application/json",
      },
    });
    if (!resp.ok) {
      throw new Error(`Jellyfin returned HTTP ${resp.status}`);
    }
    const text = await resp.text();
    return text ? JSON.parse(text) : {};
  }

  function createDislikeButton(ratingBtn) {
    const btn = document.createElement("button");
    btn.type = "button";

    if (ratingBtn.classList.contains("detailButton")) {
      btn.className = `button-flat detailButton ${BTN_CLASS}`;
      btn.innerHTML =
        '<div class="detailButton-content"><span class="material-icons detailButton-icon thumb_down" aria-hidden="true"></span></div>';
    } else if (ratingBtn.classList.contains("cardOverlayButton")) {
      btn.className = `cardOverlayButton cardOverlayButton-hover itemAction paper-icon-button-light ${BTN_CLASS}`;
      btn.setAttribute("data-action", "none");
      btn.innerHTML =
        '<span class="material-icons cardOverlayButtonIcon cardOverlayButtonIcon-hover thumb_down" aria-hidden="true"></span>';
    } else {
      btn.className = `autoSize paper-icon-button-light ${BTN_CLASS}`;
      btn.innerHTML =
        '<span class="xlargePaperIconButton material-icons thumb_down" aria-hidden="true"></span>';
    }

    btn.addEventListener("click", async (ev) => {
      ev.preventDefault();
      ev.stopPropagation();

      const itemId = ratingBtn.getAttribute("data-id");
      const serverId = ratingBtn.getAttribute("data-serverid");
      if (!itemId) return;

      const currentlyDisliked = ratingBtn.getAttribute("data-likes") === "false";
      const nextDislike = !currentlyDisliked;

      btn.classList.add(LOADING_CLASS);
      try {
        const result = await setDislikeState(itemId, serverId, nextDislike);
        const likesAttr = result.Likes === true ? "true" : result.Likes === false ? "false" : "";
        syncItemButtons(itemId, likesAttr);
        if (likesAttr === "false") {
          showToast("Marked as disliked — click again to undo", false);
        } else {
          showToast("Dislike cleared", false);
        }
      } catch (err) {
        showToast(`Failed to update rating: ${err.message}`, true);
      } finally {
        btn.classList.remove(LOADING_CLASS);
      }
    });

    return btn;
  }

  function syncItemButtons(itemId, likesAttr) {
    const ratingBtns = document.querySelectorAll(`button[is="emby-ratingbutton"][data-id="${CSS.escape(itemId)}"]`);
    ratingBtns.forEach((rb) => {
      rb.setAttribute("data-likes", likesAttr);
      const sibling = rb.nextElementSibling;
      if (sibling && sibling.classList.contains(BTN_CLASS)) {
        updateButtonAppearance(rb, sibling);
      }
    });
  }

  function updateButtonAppearance(ratingBtn, dislikeBtn) {
    const itemId = ratingBtn.getAttribute("data-id");
    const isHidden = ratingBtn.classList.contains("hide") || !itemId;
    dislikeBtn.classList.toggle("hide", isHidden);

    const disliked = ratingBtn.getAttribute("data-likes") === "false";
    dislikeBtn.classList.toggle(DISLIKED_CLASS, disliked);
    dislikeBtn.setAttribute("aria-pressed", disliked ? "true" : "false");
    dislikeBtn.title = disliked
      ? "Disliked (click to clear rating)"
      : "Dislike (mark for cleanup)";
    dislikeBtn.setAttribute("aria-label", dislikeBtn.title);
  }

  function syncAllButtons() {
    syncScheduled = false;
    ensureStyles();
    const ratingButtons = document.querySelectorAll('button[is="emby-ratingbutton"]');
    ratingButtons.forEach((ratingBtn) => {
      let dislikeBtn = ratingBtn.nextElementSibling;
      if (!dislikeBtn || !dislikeBtn.classList.contains(BTN_CLASS)) {
        dislikeBtn = createDislikeButton(ratingBtn);
        ratingBtn.insertAdjacentElement("afterend", dislikeBtn);
      }
      updateButtonAppearance(ratingBtn, dislikeBtn);
    });
  }

  function scheduleSync() {
    if (syncScheduled) return;
    syncScheduled = true;
    requestAnimationFrame(syncAllButtons);
  }

  function start() {
    ensureStyles();
    syncAllButtons();
    const observer = new MutationObserver((mutations) => {
      for (const m of mutations) {
        if (m.type === "childList") {
          scheduleSync();
          return;
        }
        if (
          m.type === "attributes" &&
          m.target instanceof Element &&
          m.target.getAttribute("is") === "emby-ratingbutton"
        ) {
          scheduleSync();
          return;
        }
      }
    });
    observer.observe(document.documentElement, {
      childList: true,
      subtree: true,
      attributes: true,
      attributeFilter: ["data-id", "data-likes", "class"],
    });
  }

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", start, { once: true });
  } else {
    start();
  }
})();
