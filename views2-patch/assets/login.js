(function () {
  "use strict";
  // 复用 relay.js 暴露的翻译函数；缺失时回退中文常量。
  function T(k, fallback) {
    return (window.RelayI18N && window.RelayI18N.t) ? window.RelayI18N.t(k) : fallback;
  }
  var awaiting2FA = false;
  var usernameInput = document.getElementById("username");
  var passwordInput = document.getElementById("password");
  var codeInput = document.getElementById("totpCode");
  var twoFARow = document.getElementById("twoFARow");
  var backBtn = document.getElementById("twoFABack");
  var msg = document.getElementById("loginMsg");
  var btn = document.getElementById("loginBtn");
  var form = document.getElementById("loginForm");
  function clearCodeInvalid() {
    codeInput.removeAttribute("aria-invalid");
  }
  function markCodeInvalid() {
    codeInput.setAttribute("aria-invalid", "true");
    codeInput.focus();
    codeInput.select();
  }
  function setBusy(busy, labelKey, fallback) {
    btn.disabled = busy;
    backBtn.disabled = busy;
    if (busy) btn.setAttribute("aria-busy", "true");
    else btn.removeAttribute("aria-busy");
    btn.textContent = busy ? T("login.busy", "登 录中…") : T(labelKey || (awaiting2FA ? "login.2fa.submit" : "login.submit"), fallback || (awaiting2FA ? "验证并登录" : "登 录"));
  }
  function parseResponse(r) {
    return r.text().then(function (raw) {
      try { return raw ? JSON.parse(raw) : {}; } catch (e) { return { msg: T("login.parse", "服务返回了无法解析的响应") }; }
    });
  }
  function resetToPassword(message) {
    awaiting2FA = false;
    twoFARow.hidden = true;
    usernameInput.disabled = false;
    passwordInput.disabled = false;
    codeInput.value = "";
    clearCodeInvalid();
    btn.textContent = T("login.submit", "登 录");
    msg.textContent = message || "";
    setBusy(false);
    usernameInput.focus();
  }
  function enter2FA() {
    awaiting2FA = true;
    usernameInput.disabled = true;
    passwordInput.disabled = true;
    twoFARow.hidden = false;
    codeInput.value = "";
    clearCodeInvalid();
    btn.textContent = T("login.2fa.submit", "验证并登录");
    msg.textContent = T("login.2fa.required", "请输入两步验证码");
    setBusy(false);
    requestAnimationFrame(function () { codeInput.focus(); });
  }
  function submitLogin() {
    if (btn.disabled) return;
    if (awaiting2FA) {
      var code = codeInput.value.trim();
      if (!code) { msg.textContent = T("login.2fa.empty", "请输入两步验证码"); markCodeInvalid(); return; }
      setBusy(true, "login.2fa.submit", "验证并登录");
      msg.textContent = T("login.2fa.busy", "正在验证…");
      fetch("/login/2fa", {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/x-www-form-urlencoded" },
        body: new URLSearchParams({ code: code })
      }).then(parseResponse).then(function (r) {
        if (r.code === 200) { location.href = "index.html"; return; }
        var text = r.msg || r.message || T("login.2fa.fail", "验证码错误或已过期");
        if (/过期|重新输入/.test(text)) { resetToPassword(T("login.2fa.expired", "登录验证已过期，请重新输入用户名和密码")); return; }
        msg.textContent = text;
        setBusy(false, "login.2fa.submit", "验证并登录");
        markCodeInvalid();
      }).catch(function () {
        msg.textContent = T("login.network", "网络错误，请稍后重试");
        setBusy(false, "login.2fa.submit", "验证并登录");
      });
      return;
    }
    var un = document.getElementById("username").value.trim();
    var pw = document.getElementById("password").value;
    if (!un || !pw) { msg.textContent = T("login.empty", "请输入用户名与密码"); return; }
    setBusy(true, "login.submit", "登 录");
    msg.textContent = T("login.busy", "登录中…");
    fetch("/login", {
      method: "POST",
      credentials: "same-origin",
      headers: { "Content-Type": "application/x-www-form-urlencoded" },
      body: new URLSearchParams({ username: un, password: pw })
    }).then(parseResponse).then(function (r) {
      if (r.code === 200) {
        if (r.data && r.data.two_factor_required === true) {
          enter2FA();
          return;
        }
        location.href = "index.html";
        return;
      }
      msg.textContent = r.msg || T("login.fail", "登录失败");
      setBusy(false);
    }).catch(function () {
      msg.textContent = T("login.network", "网络错误，请稍后重试");
      setBusy(false);
    });
  }
  form.addEventListener("submit", function (e) {
    e.preventDefault();
    submitLogin();
  });
  codeInput.addEventListener("input", function () {
    clearCodeInvalid();
    var start = codeInput.selectionStart;
    var end = codeInput.selectionEnd;
    var upper = codeInput.value.toUpperCase();
    if (upper !== codeInput.value) {
      codeInput.value = upper;
      if (document.activeElement === codeInput && start != null && end != null) codeInput.setSelectionRange(start, end);
    }
  });
  backBtn.addEventListener("click", function () {
    if (backBtn.disabled) return;
    backBtn.disabled = true;
    btn.disabled = true;
    fetch("/login/2fa/cancel", { method: "POST", credentials: "same-origin" }).catch(function () {}).then(function () {
      backBtn.disabled = false;
      resetToPassword("");
    });
  });
  fetch("/login", { credentials: "same-origin" }).then(function (r) {
    if (r.ok) location.href = "index.html";
  }).catch(function () {});
})();
