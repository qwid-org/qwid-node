        const API_BASE = window.location.pathname.replace(/\/+$/, '');
        let walletLoaded = false;

        // Page actions (WEBUI-CSP): the page carries no inline handler, so its
        // CSP can refuse inline script. An element names the function it runs in
        // data-click, data-change or data-enter (Enter pressed, on keyup) and an
        // optional string argument in data-arg; the function is called with that
        // argument or none - never with the event. An unknown name stops here, at
        // load, not at the first click.
        document.querySelectorAll('[data-click],[data-change],[data-enter]').forEach(el => {
            const bind = (attr, type, accept) => {
                const name = el.getAttribute(attr);
                if (name === null) return;
                const fn = window[name];
                if (typeof fn !== 'function') throw new Error('page action ' + name + ' is not a function');
                const arg = el.getAttribute('data-arg');
                el.addEventListener(type, event => {
                    if (!accept(event)) return;
                    if (arg === null) fn(); else fn(arg);
                });
            };
            bind('data-click', 'click', () => true);
            bind('data-change', 'change', () => true);
            bind('data-enter', 'keyup', event => event.key === 'Enter');
        });

        // Tab switching
        document.querySelectorAll('.tab').forEach(tab => {
            tab.addEventListener('click', () => {
                document.querySelectorAll('.tab').forEach(t => t.classList.remove('active'));
                document.querySelectorAll('.panel').forEach(p => p.classList.remove('active'));
                tab.classList.add('active');
                document.getElementById('panel-' + tab.dataset.tab).classList.add('active');
                // Load data for specific tabs
                if (tab.dataset.tab === 'dex') {
                    if (document.getElementById('dexTokenSelect').options.length === 1) refreshTokens();
                    else updateDexToken();
                }
                if (tab.dataset.tab === 'peers') {
                    updatePeers();
                }
                if (tab.dataset.tab === 'recovery') {
                    loadRecovery();
                }
            });
        });

        function showTab(tabName) {
            document.querySelectorAll('.tab').forEach(t => t.classList.remove('active'));
            document.querySelectorAll('.panel').forEach(p => p.classList.remove('active'));
            const tabBtn = document.querySelector('.tab[data-tab="' + tabName + '"]');
            if (tabBtn) tabBtn.classList.add('active');
            const panel = document.getElementById('panel-' + tabName);
            if (panel) panel.classList.add('active');
        }

        // Recovery tab: the server does prepare/bind/reveal with the loaded
        // wallet; the browser shows where the recovery stands.
        // Stage 2C texts served with the account (GetAccount, keyactions.UITexts).
        let uiTexts = {};

        function escapeHtml(t) {
            return String(t).replace(/[&<>"']/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
        }

        async function loadRecovery() {
            const box = document.getElementById('recoveryStatus');
            const bindCard = document.getElementById('recoveryBindCard');
            const revealCard = document.getElementById('recoveryRevealCard');
            try {
                const res = await api('/api/recovery/status');
                if (res.error) {
                    box.textContent = res.error;
                    bindCard.style.display = 'none';
                    revealCard.style.display = 'none';
                    return;
                }
                let html = 'Account: ' + escapeHtml(res.identity) + '<br>';
                if (res.mode === 'none') {
                    html += '<span style="color:var(--clay);">Nothing to recover.</span> ' + escapeHtml(res.reason || '');
                    box.innerHTML = html;
                    bindCard.style.display = 'none';
                    revealCard.style.display = 'none';
                    return;
                }
                if (res.mode === 'address') {
                    html += 'Route: <b>opening an account that never registered a key</b>, with its old ' + escapeHtml(res.oldScheme) + ' key<br>';
                } else {
                    html += 'Route: <b>recovery through your recovery commitment</b><br>';
                }
                html += 'New key: ' + escapeHtml(res.newKey) + ' (' + escapeHtml(res.newKeyScheme) + ')<br>';
                html += 'Current block: ' + escapeHtml(res.height) + '<br>';
                const b = res.bind || {};
                const counts = res.verdict === 'counts';
                if (b.exists) {
                    html += 'Bind: on chain since block ' + escapeHtml(b.height) + ', reveal possible from block ' + escapeHtml(b.readyAt) + ', expires after block ' + escapeHtml(b.expiresAt);
                } else {
                    html += 'Bind: not sent yet';
                }
                if (res.bindNote) {
                    html += '<br>Bind window: ' + escapeHtml(res.bindNote);
                }
                if (res.verdict === 'hold') {
                    html += '<br>The web UI cannot keep a bind waiting that long. On this machine run<br>go run ./cmd/recoverKey bind -wallet &lt;paying wallet&gt; -max-bind-spend &lt;QWD&gt; -data ' + escapeHtml(res.bindData) + '<br>and keep it running until the bind is on chain.';
                }
                if (res.fundingAdvice) {
                    html += '<br>' + escapeHtml(res.fundingAdvice);
                }
                box.innerHTML = html;
                document.getElementById('recoveryBindAddress').textContent = res.bindAddress;
                document.getElementById('recoveryBindData').textContent = res.bindData;
                bindCard.style.display = res.verdict === 'send' ? 'block' : 'none';
                revealCard.style.display = counts ? 'block' : 'none';
                const info = document.getElementById('recoveryRevealInfo');
                const btn = document.getElementById('recoveryRevealButton');
                if (counts) {
                    const left = b.readyAt - (res.height + 1);
                    if (left > 0) {
                        info.textContent = left + ' more block(s) until the reveal is possible (about ' +
                            Math.ceil(left * 10 / 60) + ' min). Refresh to check.';
                        btn.disabled = true;
                    } else {
                        info.textContent = 'The bind is old enough: you can send the reveal now.';
                        btn.disabled = false;
                    }
                }
            } catch (e) {
                box.textContent = 'Failed to load the recovery status: ' + e.message;
            }
        }

        async function recoveryBind() {
            const payerWallet = parseInt(document.getElementById('recoveryPayerWallet').value, 10);
            const payerPassword = document.getElementById('recoveryPayerPassword').value;
            const maxBindSpend = document.getElementById('recoveryBindSpend').value.trim();
            if (isNaN(payerWallet) || !payerPassword || !maxBindSpend) {
                showMessage('Give the paying wallet number, its password and the most the bind may cost', 'error');
                return;
            }
            try {
                let res = await api('/api/recovery/bind', 'POST', { payerWallet, payerPassword, maxBindSpend });
                if (!res.error && res.confirm) {
                    if (!window.confirm(res.message + '\n\nSend the bind?')) {
                        document.getElementById('recoveryPayerPassword').value = '';
                        showMessage('Nothing sent.');
                        return;
                    }
                    res = await api('/api/recovery/bind', 'POST', { payerWallet, payerPassword, maxBindSpend, confirm: true });
                }
                document.getElementById('recoveryPayerPassword').value = '';
                const plan = res.plan || '';
                while (!res.error && res.pending) {
                    showMessage(res.message + '. ' + plan);
                    await new Promise(resolve => setTimeout(resolve, 5000));
                    res = await api('/api/recovery/bind?poll=1', 'POST', {});
                }
                if (res.error) {
                    showMessage(res.error, 'error');
                } else {
                    showMessage(res.message);
                }
                loadRecovery();
            } catch (e) {
                showMessage('Bind tracking interrupted: ' + e.message + '. Open Recovery and check whether the bind is on chain.', 'error');
            }
        }

        let trackingRecovery = false;
        let requestedRevealPrice;
        document.getElementById('recoveryRaise').onclick = () => {
            requestedRevealPrice = document.getElementById('recoveryGasPrice').value;
        };
        async function recoveryReveal() {
            if (trackingRecovery) return;
            trackingRecovery = true;
            try {
                let res = await api('/api/recovery/reveal?gasPrice=' + encodeURIComponent(document.getElementById('recoveryGasPrice').value), 'POST', {});
                while (res.pending) {
                    document.getElementById('recoveryRaise').hidden = false;
                    document.getElementById('recoveryRevealInfo').textContent = res.message + '. Keep this tab open and stay logged in for automatic fee increases. ' + res.txHash;
                    await new Promise(resolve => setTimeout(resolve, 5000));
                    const priceQuery = requestedRevealPrice ? '&gasPrice=' + encodeURIComponent(requestedRevealPrice) : '';
                    requestedRevealPrice = undefined;
                    res = await api('/api/recovery/reveal?hash=' + encodeURIComponent(res.txHash) + priceQuery, 'POST', {});
                }
                if (res.error) {
                    showMessage(res.error, 'error');
                } else {
                    showMessage(res.message + ' Hash: ' + res.txHash);
                    loadRecovery();
                }
            } catch (e) {
                showMessage('Recovery tracking interrupted: ' + e.message + '. Open Recovery and press Send reveal to resume.', 'error');
            } finally {
                trackingRecovery = false;
                requestedRevealPrice = undefined;
                document.getElementById('recoveryRaise').hidden = true;
            }
        }

        // Show message
        let messageTimer;
        function showMessage(text, type = 'success') {
            const msg = document.getElementById('message');
            msg.textContent = text;
            msg.className = 'alert alert-' + type;
            msg.style.display = 'block';
            clearTimeout(messageTimer);
            messageTimer = setTimeout(() => msg.style.display = 'none', 5000);
        }

        // API calls
        // A read a timer makes (background) is marked, so it does not keep an
        // untouched session from locking after 30 minutes.
        async function api(endpoint, method = 'GET', body = null, background = false) {
            const options = { method, headers: { 'Content-Type': 'application/json' } };
            if (background) options.headers['X-QWID-Background'] = '1';
            if (body) options.body = JSON.stringify(body);
            const res = await fetch(API_BASE + endpoint, options);
            if (res.status === 401 && walletLoaded) {
                walletLoaded = false;
                clearPasswordFields();
                showMessage('The wallet is locked (30 minutes without use, a logout or another session). Load it again.', 'error');
            }
            return res.json();
        }

        // The page keeps no password it no longer needs: an unlock password
        // leaves its field when it is read, and every password field is
        // emptied when the wallet locks, so nobody at the window can open the
        // wallet again - or read a password - without typing it.
        function takeSecret(id) {
            const field = document.getElementById(id);
            const value = field.value;
            field.value = '';
            return value;
        }

        function clearPasswordFields() {
            for (const id of ['walletPassword', 'currentPassword', 'newPassword', 'confirmPassword', 'recoveryPayerPassword']) {
                document.getElementById(id).value = '';
            }
        }

        // COORD-04: a transaction is quoted first (its gas price, declared gas
        // and fee; nothing signed or sent) and signed only once the user
        // accepts the fee. A failed send says itself whether sending it again
        // is safe.
        function gasPrice() { return document.getElementById('gasPrice').value.trim(); }
        async function apiSigned(endpoint, body) {
            body.gasPrice = gasPrice();
            const q = await api(endpoint, 'POST', Object.assign({}, body, { quote: true }));
            if (q.error) {
                transactionNotice('Transaction not sent', q.error, 'error');
                return q;
            }
            if (!q.quote) {
                if (q.txHash) trackTransaction(q.txHash, endpoint);
                return q;
            }
            if (!confirm((q.note ? q.note + ' ' : '') + 'Fee: at most ' + q.fee + '. Sign and send?')) return { error: 'Not sent.' };
            // A contract is tried for its quote: send the gas the user accepted.
            if (q.contractGas) body = Object.assign({}, body, { gas: q.gasUsage });
            let res;
            try {
                res = await api(endpoint, 'POST', body);
            } catch (e) {
                res = {error: 'No submission result received. Check Pending before retrying. ' + e.message, resend: false};
            }
            if (res.error) {
                const title = res.resend === false ? 'Submission status unknown' :
                    res.resend === true ? 'Transaction rejected' : 'Transaction not sent';
                transactionNotice(title, res.error, 'error');
            } else if (res.txHash) {
                trackTransaction(res.txHash, endpoint);
            }
            return res;
        }

        function transactionNotice(title, message, kind, hash) {
            const card = document.createElement('section');
            card.className = 'tx-notice alert-' + kind;
            const heading = document.createElement('strong');
            heading.textContent = title;
            const dismiss = document.createElement('button');
            dismiss.type = 'button';
            dismiss.textContent = '×';
            dismiss.setAttribute('aria-label', 'Dismiss notification');
            dismiss.onclick = () => card.remove();
            const text = document.createElement('p');
            text.textContent = message;
            card.append(heading, dismiss, text);
            if (hash) {
                const details = document.createElement('button');
                details.className = 'tx-hash';
                details.title = 'View transaction details';
                details.textContent = hash;
                details.onclick = () => {
                    showTab('details');
                    document.getElementById('searchQuery').value = hash;
                    searchDetails();
                };
                card.appendChild(details);
            }
            document.getElementById('transactionNotices').prepend(card);
            return card;
        }

        async function trackTransaction(hash, endpoint) {
            const isDex = endpoint.startsWith('/api/dex/');
            const pending = transactionNotice('Transaction submitted', 'Waiting for block inclusion.', 'warning', hash);
            const finish = (title, text, kind) => {
                pending.remove();
                transactionNotice(title, text, kind, hash);
            };
            const deadline = Date.now() + 5 * 60 * 1000;
            while (Date.now() < deadline) {
                await new Promise(resolve => setTimeout(resolve, 5000));
                try {
                    const res = await api('/api/details?summary=1&hash=' + encodeURIComponent(hash), 'GET', null, true);
                    if (res.type !== 'transaction') continue;
                    if (res.location === 'confirmed_db') {
                        if (res.execution === 'failed') {
                            finish(isDex ? 'DEX order skipped' : 'Contract execution failed',
                                (res.reason || 'Execution failed') + '. The transaction fee was charged.', 'error');
                        } else if (res.execution === 'completed') {
                            finish('Transaction confirmed', 'Included in a block and executed successfully.', 'success');
                        } else {
                            if (isDex) {
                                finish('Included in a block', 'This node did not report the DEX execution result.', 'warning');
                            } else {
                                finish('Transaction confirmed', 'The node confirmed inclusion in a block.', 'success');
                            }
                        }
                        return;
                    }
                    if (res.location === 'cancelled' || res.location === 'expired') {
                        finish('Transaction ' + res.location, 'The node marked this transaction as ' + res.location + '.', 'warning');
                        return;
                    }
                    if (res.location === 'confirmed_db+escrow' || res.location === 'confirmed_db+multisig') {
                        finish('Transaction held', res.location.endsWith('escrow') ? 'Included and waiting in escrow.' : 'Included and waiting for multisig approvals.', 'warning');
                        return;
                    }
                } catch {
                    // A missed RPC response leaves the outcome unknown.
                }
            }
            finish('Confirmation pending', 'Check Details for the latest status before sending again.', 'warning');
        }

        // Load wallet
        async function loadWallet() {
            const walletNumber = parseInt(document.getElementById('walletNumber').value) || 0;
            const password = takeSecret('walletPassword');

            try {
                const res = await api('/api/wallet/load', 'POST', { walletNumber, password });
                if (res.error) {
                    showMessage(res.error, 'error');
                } else {
                    showMessage('Wallet loaded successfully!');
                    walletLoaded = true;
                    document.getElementById('walletInfoCard').style.display = 'block';
                    document.getElementById('walletDetails').innerHTML = '<p class="wallet-info">Address: ' + escapeHtml(res.address) + '</p>';
                    if (res.warnings && res.warnings.length > 0) {
                        res.warnings.forEach(w => showMessage(w, 'warning'));
                    }
                    if (res.migrationNotice) {
                        alert(res.migrationNotice);
                    }
                    updateAccount();
                    checkWallet(); // Update encryption status
                }
            } catch (e) {
                showMessage('Failed to load wallet: ' + e.message, 'error');
            }
        }

        async function lockWallet() {
            clearPasswordFields();
            try {
                const res = await api('/api/logout', 'POST', {});
                if (res.error) throw new Error(res.error);
                location.reload();
            } catch (e) {
                showMessage('Failed to lock wallet: ' + e.message, 'error');
            }
        }

        // Create new wallet
        async function createWallet() {
            const walletNumber = parseInt(document.getElementById('walletNumber').value) || 0;
            const password = takeSecret('walletPassword');

            if (!password) {
                showMessage('Please enter a password', 'error');
                return;
            }

            try {
                const res = await api('/api/wallet/create', 'POST', { walletNumber, password });
                if (res.error) {
                    showMessage(res.error, 'error');
                } else {
                    showMessage('Wallet created. It has NO recovery phrase — back up the wallet file!');
                    walletLoaded = true;
                    document.getElementById('walletInfoCard').style.display = 'block';
                    let html = '<p class="wallet-info">Address: ' + escapeHtml(res.address) + '</p>';
                    if (res.warning) html += '<p class="wallet-info"><strong>No recovery phrase:</strong> ' + escapeHtml(res.warning) + '</p>';
                    document.getElementById('walletDetails').innerHTML = html;
                    updateAccount();
                    checkWallet();
                }
            } catch (e) {
                showMessage('Failed to create wallet: ' + e.message, 'error');
            }
        }

        // Change password
        async function changePassword() {
            const currentPassword = document.getElementById('currentPassword').value;
            const newPassword = document.getElementById('newPassword').value;
            const confirmPassword = document.getElementById('confirmPassword').value;

            if (newPassword !== confirmPassword) {
                showMessage('Passwords do not match', 'error');
                return;
            }

            try {
                const res = await api('/api/wallet/change-password', 'POST', { currentPassword, newPassword });
                if (res.error) {
                    showMessage(res.error, 'error');
                } else {
                    showMessage('Password changed successfully!');
                    document.getElementById('currentPassword').value = '';
                    document.getElementById('newPassword').value = '';
                    document.getElementById('confirmPassword').value = '';
                }
            } catch (e) {
                showMessage('Failed to change password: ' + e.message, 'error');
            }
        }

        // Format a seconds count as a compact ETA, e.g. "2h 15m", "4m 36s", "45s".
        function formatEta(s) {
            if (s < 60) return s + 's';
            if (s < 3600) return Math.floor(s / 60) + 'm ' + (s % 60) + 's';
            if (s < 86400) return Math.floor(s / 3600) + 'h ' + Math.floor((s % 3600) / 60) + 'm';
            return Math.floor(s / 86400) + 'd ' + Math.floor((s % 86400) / 3600) + 'h';
        }

        // Update stats
        async function updateStats() {
            try {
                const res = await api('/api/stats');
                if (!res.error) {
                    document.getElementById('nodeInfo').textContent =
                        'Node: ' + res.nodeIP + ' | Account: ' + res.delegatedAccount;
                    document.getElementById('blockHeight').textContent = res.height + ' / ' + res.heightMax;
                    document.getElementById('txInBlock').textContent = res.transactions;
                    document.getElementById('txPending').textContent = res.transactionsPending;
                    document.getElementById('difficulty').textContent = res.difficulty;
                    document.getElementById('tps').textContent = res.tps.toFixed(2);
                    // No ticker: QWD is not traded anywhere yet, so the
                    // oracle carries a fixed price and calling it
                    // QWD/USD would assert a market price that does not exist.
                    document.getElementById('priceOracle').textContent = res.priceOracle.toFixed(2);
                    document.getElementById('randOracle').textContent = res.randOracle;

                    const syncIndicator = document.getElementById('syncIndicator');
                    const accountSyncIndicator = document.getElementById('accountSyncIndicator');
                    const syncStatusText = document.getElementById('syncStatusText');
                    if (res.syncing) {
                        syncIndicator.classList.remove('synced');
                        accountSyncIndicator.classList.remove('synced');
                        let txt = 'Syncing... ' + res.syncRemaining.toLocaleString() + ' blocks left';
                        if (res.syncBlocksPerSec > 0) {
                            txt += ' @ ' + res.syncBlocksPerSec.toFixed(1) + ' blk/s';
                        }
                        txt += (res.syncEtaSeconds >= 0)
                            ? ', ETA ' + formatEta(res.syncEtaSeconds)
                            : ', ETA: estimating…';
                        syncStatusText.textContent = txt;
                    } else {
                        syncIndicator.classList.add('synced');
                        accountSyncIndicator.classList.add('synced');
                        syncStatusText.textContent = 'Synced';
                    }
                }
            } catch (e) {
                console.error('Failed to update stats:', e);
            }
        }

        // Reports what changed, per component, because the components have
        // different causes and mixing them hides the interesting one:
        //
        //   rewards   — block rewards, credited to StakingRewards roughly every
        //               10 s on a validator. At the current supply that is about
        //               41 QWD per block, which swamps everything else.
        //   available — ordinary transfers AND the moment an escrow transaction
        //               settles. This is the signal worth watching.
        //   staked    — stake and unstake only.
        //
        // A single delta on total holdings reported "+80 QWD" for two blocks
        // mined and said nothing about a 123 QWD escrow settling.
        //
        // Still not a per-transaction running balance: historical balances are
        // not stored, and deriving one from the transaction list would place an
        // escrow debit at the transaction's own height instead of at
        // settlement — misreporting the very moment this is meant to reveal.
        let lastAmounts = null;
        let balanceDeltaTimer = null;

        function showBalanceChange(res) {
            const el = document.getElementById('balanceDelta');
            const now = {
                available: res.balance,
                staked: res.stakedAmount,
                rewards: res.rewardsAmount
            };
            if (lastAmounts === null) {
                lastAmounts = now;
                el.textContent = '';
                return;
            }

            let html = '';
            let touchedAvailable = false;
            for (const key of ['available', 'staked', 'rewards']) {
                const diff = now[key] - lastAmounts[key];
                if (Math.abs(diff) < 1e-8) continue;
                if (key === 'available') touchedAvailable = true;
                const up = diff > 0;
                const color = up ? '#31633e' : '#93353e';
                const text = (up ? '▲ +' : '▼ ') + diff.toFixed(8) + ' ' + key;
                html += '<span style="color:' + escapeHtml(color) + ';">' + escapeHtml(text) + '</span> &nbsp; ';
            }
            lastAmounts = now;
            if (!html) return;   // unchanged: keep the previous note

            const stamp = new Date().toLocaleTimeString();
            el.innerHTML = html + '<span style="color:var(--quiet);">at ' + escapeHtml(stamp) + '</span>';
            // A change in "available" is the one that can mean an escrow just
            // settled, so keep it emphasised for longer than reward noise.
            clearTimeout(balanceDeltaTimer);
            balanceDeltaTimer = setTimeout(() => { el.style.opacity = '0.55'; },
                touchedAvailable ? 60000 : 8000);
            el.style.opacity = '1';
        }

        // Update account
        async function updateAccount(background = false) {
            if (!walletLoaded) return;

            try {
                const res = await api('/api/account', 'GET', null, background);
                if (!res.error) {
                    showBalanceChange(res);
                    document.getElementById('totalBalance').textContent = res.totalHoldings.toFixed(8);
                    document.getElementById('availableBalance').textContent = res.balance.toFixed(8) + ' QWD';
                    document.getElementById('stakedAmount').textContent = res.stakedAmount.toFixed(8) + ' QWD';
                    document.getElementById('lockedAmount').textContent = res.lockedAmount.toFixed(8) + ' QWD';
                    document.getElementById('rewardsAmount').textContent = res.rewardsAmount.toFixed(8) + ' QWD';

                    if (res.stakingDetails && res.stakingDetails.length > 0) {
                        let html = '';
                        res.stakingDetails.forEach(s => {
                            html += '<div class="staking-row">';
                            html += '<span>Delegated account ' + escapeHtml(s.delegatedAccount) + ' (' + escapeHtml(s.delegatedAddress.substring(0, 16)) + '…)</span>';
                            html += '<span>Staked: ' + escapeHtml(s.staked.toFixed(4)) + ' | ' + escapeHtml(s.rewardsLine) + '</span>';
                            html += '</div>';
                            // Stage 2C: the operator and a recorded change, and whose each lock is.
                            if (s.operatorNote) {
                                html += '<div style="font-size:11px;color:var(--quiet);margin:0 0 4px 10px;word-break:break-all;">' + escapeHtml(s.operatorNote) + '</div>';
                            }
                            (s.locks || []).forEach(l => {
                                const whose = l.own ? 'your own lock' : l.note;
                                html += '<div style="font-size:11px;color:var(--quiet);margin:0 0 4px 10px;word-break:break-all;">Locked ' + escapeHtml(l.remaining.toFixed(8)) + ' QWD, fully released at block ' + escapeHtml(l.releasedAt) + ' - ' + escapeHtml(whose) + '</div>';
                            });
                        });
                        document.getElementById('stakingDetails').innerHTML = html;
                    }

                    // Account details
                    document.getElementById('accountEscrowDelay').textContent = res.escrowDelay || '0';
                    const msEl = document.getElementById('accountMultiSig');
                    if (res.multiSignNumber && res.multiSignAddresses && res.multiSignAddresses.length) {
                        // Show who may sign, not just how many are needed.
                        const signers = res.multiSignAddresses.map(a => a.substring(0, 20) + '…').join('\n');
                        msEl.innerHTML = escapeHtml(res.multiSignNumber + ' of ' + res.multiSignAddresses.length) + '<div style="font-size:11px;font-family:monospace;color:var(--quiet);margin-top:4px;white-space:pre-line;">' + escapeHtml(signers) + '</div>';
                    } else {
                        msEl.textContent = res.multiSignNumber || '0';
                    }
                    // Stage 2C texts, from the node-side constants (keyactions).
                    if (res.texts) {
                        uiTexts = res.texts;
                        document.getElementById('lockBoundNote').textContent = res.texts.lockBound || '';
                        document.getElementById('thirdPartyLockNote').textContent = res.texts.thirdPartyLock || '';
                        document.getElementById('operatorCheckboxText').textContent = res.texts.operatorCheckbox || 'Intend to be an Operator';
                        document.getElementById('operatorFlagNote').textContent = res.texts.operatorFlag || '';
                        document.getElementById('policyMaturityNote').textContent = res.texts.policyMaturity || '';
                        document.getElementById('policyWarningNote').textContent =
                            (res.texts.policyPooledTransfer || '') + ' ' + (res.texts.policyHoldFee || '');
                    }
                    const pp = res.pendingPolicy;
                    document.getElementById('accountPendingPolicy').textContent = pp ? ('takes force at block ' + pp.takesForceAt) : 'none';
                    document.getElementById('pendingPolicyBox').style.display = pp ? 'block' : 'none';
                    document.getElementById('pendingPolicyText').textContent = pp ? pp.note : '';
                    document.getElementById('accountSentCount').textContent = res.sentCount || '0';
                    document.getElementById('accountRecvCount').textContent = res.receivedCount || '0';
                }
            } catch (e) {
                console.error('Failed to update account:', e);
            }

            // Fetch pubkey registration info
            try {
                const pk = await api('/api/pubkey-info', 'GET', null, background);
                if (pk.error) throw new Error(pk.error);
                if (typeof pk.hasPrimary !== 'boolean' || typeof pk.hasSecondary !== 'boolean' ||
                    (pk.addresses != null && (!Array.isArray(pk.addresses) ||
                        pk.addresses.some(a => !a || !/^qwdkey2[a-z0-9]{38}$/.test(a.address) || !/^[0-9a-f]{40}$/.test(a.addressHex))))) {
                    throw new Error('Invalid public key information from node');
                }
                const primaryEl = document.getElementById('primaryPubKeyStatus');
                if (pk.hasPrimary) {
                    primaryEl.textContent = 'Registered';
                    primaryEl.style.color = '#31633e';
                } else {
                    primaryEl.textContent = 'NOT Registered';
                    primaryEl.style.color = '#93353e';
                }

                const secondaryEl = document.getElementById('secondaryPubKeyStatus');
                if (pk.hasSecondary) {
                    secondaryEl.textContent = 'Registered';
                    secondaryEl.style.color = '#31633e';
                } else {
                    secondaryEl.textContent = 'NOT Registered';
                    secondaryEl.style.color = '#93353e';
                }

                if (pk.addresses && pk.addresses.length > 0) {
                    let html = '<div style="font-size:12px;color:var(--quiet);margin-top:5px;">';
                    html += '<div style="margin-bottom:5px;">Registered Addresses:</div>';
                    pk.addresses.forEach(a => {
                        const label = a.primary ? 'Primary' : 'Secondary';
                        const color = a.primary ? '#315e73' : '#68446c';
                        html += '<div style="margin-bottom:3px;">';
                        html += '<span style="color:' + escapeHtml(color) + ';">[' + escapeHtml(label) + ']</span> ';
                        html += '<span style="color:var(--quiet);">' + escapeHtml(a.address) + '</span>';
                        html += '</div>';
                    });
                    html += '</div>';
                    document.getElementById('pubkeyAddresses').innerHTML = html;
                } else {
                    document.getElementById('pubkeyAddresses').innerHTML = '<p style="color:var(--quiet);font-size:12px;">No pubkey addresses registered. Open the account with "Register Key" (Send tab) to register one.</p>';
                }
            } catch (e) {
                for (const id of ['primaryPubKeyStatus', 'secondaryPubKeyStatus']) {
                    const el = document.getElementById(id);
                    el.textContent = 'Unknown';
                    el.style.color = '';
                }
                document.getElementById('pubkeyAddresses').textContent = e.message;
            }
        }

        // Update peers
        async function updatePeers() {
            try {
                const res = await api('/api/peers');
                if (!res.error) {
                    // Update summary
                    document.getElementById('peerSummary').textContent =
                        `Connected: ${res.peerCount} | Banned: ${res.bannedCount}`;

                    // Connected peers
                    if (res.connectedPeers && res.connectedPeers.length > 0) {
                        let html = '<table style="width:100%;border-collapse:collapse;font-size:13px;">';
                        html += '<tr style="background:var(--paper);"><th style="padding:8px;text-align:left;">IP Address</th>';
                        html += '<th style="padding:8px;text-align:center;">Trust</th>';
                        html += '<th style="padding:8px;text-align:center;">Node Peer</th>';
                        html += '<th style="padding:8px;text-align:left;">Topics</th></tr>';
                        res.connectedPeers.forEach((p, i) => {
                            const bg = i % 2 === 0 ? 'var(--cream)' : 'var(--paper)';
                            const nodePeer = p.isNodePeer ? ['Yes', '#31633e'] : ['No', 'var(--quiet)'];
                            const topics = p.topics ? p.topics.join(', ') : '-';
                            html += `<tr style="background:${escapeHtml(bg)};">`;
                            html += `<td style="padding:8px;font-family:monospace;">${escapeHtml(p.ip)}</td>`;
                            html += `<td style="padding:8px;text-align:center;">${escapeHtml(p.trustLevel)}</td>`;
                            html += `<td style="padding:8px;text-align:center;"><span style="color:${escapeHtml(nodePeer[1])};">${escapeHtml(nodePeer[0])}</span></td>`;
                            html += `<td style="padding:8px;">${escapeHtml(topics)}</td>`;
                            html += '</tr>';
                        });
                        html += '</table>';
                        document.getElementById('connectedPeersContainer').innerHTML = html;
                    } else {
                        document.getElementById('connectedPeersContainer').innerHTML = '<p style="color:var(--quiet);">No connected peers</p>';
                    }

                    // Banned peers
                    if (res.bannedPeers && res.bannedPeers.length > 0) {
                        let html = '<table style="width:100%;border-collapse:collapse;font-size:13px;">';
                        html += '<tr style="background:var(--paper);"><th style="padding:8px;text-align:left;">IP Address</th>';
                        html += '<th style="padding:8px;text-align:center;">Remaining Time</th></tr>';
                        res.bannedPeers.forEach((p, i) => {
                            const bg = i % 2 === 0 ? 'var(--cream)' : 'var(--paper)';
                            const mins = Math.floor(p.remainingTime / 60);
                            const secs = p.remainingTime % 60;
                            html += `<tr style="background:${escapeHtml(bg)};">`;
                            html += `<td style="padding:8px;font-family:monospace;color:#93353e;">${escapeHtml(p.ip)}</td>`;
                            html += `<td style="padding:8px;text-align:center;">${escapeHtml(mins)}m ${escapeHtml(secs)}s</td>`;
                            html += '</tr>';
                        });
                        html += '</table>';
                        document.getElementById('bannedPeersContainer').innerHTML = html;
                    } else {
                        document.getElementById('bannedPeersContainer').innerHTML = '<p style="color:var(--quiet);">No banned peers</p>';
                    }

                    // Whitelisted IPs
                    if (res.whitelistedIPs && res.whitelistedIPs.length > 0) {
                        let html = '<div style="display:flex;flex-wrap:wrap;gap:10px;">';
                        res.whitelistedIPs.forEach(ip => {
                            html += `<span style="background:var(--paper);padding:5px 10px;border-radius:4px;font-family:monospace;font-size:12px;">${escapeHtml(ip)}</span>`;
                        });
                        html += '</div>';
                        document.getElementById('whitelistedIPsContainer').innerHTML = html;
                    } else {
                        document.getElementById('whitelistedIPsContainer').innerHTML = '<p style="color:var(--quiet);">No whitelisted IPs</p>';
                    }
                }
            } catch (e) {
                console.error('Failed to update peers:', e);
            }
        }

        // "Register key": the preview names the real recipient (commitment
        // address for an opening, key-register address for a vouched
        // registration, your own address for the committed spare).
        async function previewRegisterKey() {
            const hint = document.getElementById('registrationHint');
            try {
                const res = await api('/api/registration-recipient');
                document.getElementById('recoveryCommitmentBox').style.display = res.needsRecoveryCommitment ? 'block' : 'none';
                if (res.error) {
                    hint.textContent = res.error;
                    hint.style.color = '#93353e';
                } else {
                    hint.style.color = 'var(--clay)';
                    hint.textContent = res.note + ' Recipient: ' + res.recipient;
                }
            } catch (e) {
                hint.textContent = 'Could not prepare the registration: ' + e.message;
            }
        }

        async function setRecoveryCommitment() {
            try {
                const res = await apiSigned('/api/set-recovery-commitment', {});
                if (res.error) {
                    showMessage(res.error, 'error');
                } else {
                    showMessage(res.message + ' Hash: ' + res.txHash);
                }
            } catch (e) {
                showMessage('Setting the recovery commitment failed: ' + e.message, 'error');
            }
        }

        async function registerKey() {
            try {
                const res = await apiSigned('/api/register-key', {});
                if (res.error) {
                    showMessage(res.error, 'error');
                } else {
                    showMessage(res.message + ' Hash: ' + res.txHash);
                }
            } catch (e) {
                showMessage('Key registration failed: ' + e.message, 'error');
            }
        }

        // Send transaction
        async function sendTransaction() {
            const recipient = document.getElementById('recipientAddress').value;
            // The typed text, parsed exactly by the server (R2-WEB-05); empty amount is 0.
            const amount = document.getElementById('sendAmount').value.trim() || '0';
            const lockedAmount = document.getElementById('sendLockedAmount').value.trim();
            const releasePerBlock = document.getElementById('releasePerBlock').value.trim();
            const delegatedAccountForLocking = document.getElementById('delegatedAccountForLocking').value || '1';
            const multiSigTxHash = document.getElementById('multiSigTxHash').value || '';
            const smartContractData = document.getElementById('smartContractData').value || '';

            if (!recipient) {
                showMessage('Please enter recipient address', 'error');
                return;
            }
            if (Number(amount) < 0) {
                showMessage('Amount cannot be negative', 'error');
                return;
            }
            if (Number(lockedAmount) > 0 && !(Number(releasePerBlock) > 0)) {
                showMessage(uiTexts.lockBound || 'A lock needs a release per block', 'error');
                return;
            }

            try {
                const res = await apiSigned('/api/send', {
                    recipient,
                    amount,
                    lockedAmount,
                    releasePerBlock,
                    delegatedAccountForLocking,
                    multiSigTxHash,
                    smartContractData
                });
                if (res.error) {
                    showMessage(res.error, 'error');
                } else {
                    showMessage('Transaction sent! Hash: ' + res.txHash);
                    // Clear form
                    document.getElementById('recipientAddress').value = '';
                    document.getElementById('sendAmount').value = '';
                    document.getElementById('multiSigTxHash').value = '';
                    document.getElementById('smartContractData').value = '';
                }
            } catch (e) {
                showMessage('Failed to send transaction: ' + e.message, 'error');
            }
        }

        // Cancel transaction
        async function cancelTransaction() {
            const txHash = document.getElementById('cancelTxHash').value;

            if (!txHash) {
                showMessage('Please enter transaction hash', 'error');
                return;
            }

            try {
                // The first request only asks what a cancellation would be
                // (S6): nothing changes until the user confirmed it.
                const q = await api('/api/cancel', 'POST', { txHash, gasPrice: gasPrice(), quote: true });
                let res;
                if (q.error) {
                    res = q;
                } else if (q.localOnly) {
                    if (!confirm(q.warning)) return;
                    res = await api('/api/cancel', 'POST', { txHash, confirmLocal: true });
                } else if (q.quote) {
                    if (!confirm('Fee: at most ' + q.fee + '. Sign and send the cancellation?')) return;
                    res = await api('/api/cancel', 'POST', { txHash, gasPrice: gasPrice() });
                    if (res.txHash) trackTransaction(res.txHash, '/api/cancel');
                } else {
                    res = q;
                }
                if (res.error) {
                    showMessage(res.error, 'error');
                } else {
                    showMessage(res.message || 'Cancel request sent');
                    document.getElementById('cancelTxHash').value = '';
                }
            } catch (e) {
                showMessage('Failed to cancel transaction: ' + e.message, 'error');
            }
        }

        // Staking functions
        async function executeStaking() {
            const action = document.querySelector('input[name="stakingAction"]:checked').value;
            const delegatedAccount = document.getElementById('stakingDelegatedAccount').value || '1';
            const amount = document.getElementById('stakingAmount').value.trim();
            const intendOperator = document.getElementById('intendOperator').checked;

            if (!(Number(amount) > 0)) {
                showMessage('Please enter a valid amount', 'error');
                return;
            }

            try {
                const res = await apiSigned('/api/staking/execute', {
                    action,
                    delegatedAccount,
                    amount,
                    intendOperator
                });
                if (res.error) {
                    showMessage(res.error, 'error');
                } else {
                    showMessage(res.message || 'Staking transaction sent! Hash: ' + res.txHash);
                    document.getElementById('stakingAmount').value = '';
                }
            } catch (e) {
                showMessage('Staking failed: ' + e.message, 'error');
            }
        }

        // Vote
        async function vote(action) {
            // Only a replacement names a scheme; a pause or un-pause is of the
            // primary in force.
            let encryptionName = '';
            if (action === 'replacePrimary') {
                encryptionName = document.getElementById('newPrimaryEncryption').value;
            } else if (action === 'replaceSecondary') {
                encryptionName = document.getElementById('newSecondaryEncryption').value;
            }

            try {
                const res = await api('/api/vote', 'POST', { action, encryptionName });
                if (res.error) {
                    showMessage(res.error, 'error');
                } else {
                    showMessage(res.message || 'Vote submitted successfully');
                }
            } catch (e) {
                showMessage('Vote failed: ' + e.message, 'error');
            }
        }

        // Pending transactions
        async function refreshPending() {
            try {
                const res = await api('/api/pending');
                if (res.error) {
                    showMessage(res.error, 'error');
                    return;
                }

                const pendingList = document.getElementById('pendingList');
                if (!res.transactions || res.transactions.length === 0) {
                    pendingList.innerHTML = '<p style="color:var(--quiet);">No pending transactions</p>';
                    return;
                }

                let html = '<div style="overflow-x:auto;">';
                html += '<p style="color:var(--quiet);margin-bottom:10px;">Total pending: ' + escapeHtml(res.count) + '</p>';
                html += '<table style="width:100%;border-collapse:collapse;font-size:12px;">';
                html += '<tr style="border-bottom:1px solid var(--line);">';
                html += '<th style="padding:8px;text-align:left;">Pool</th>';
                html += '<th style="padding:8px;text-align:left;">Status</th>';
                html += '<th style="padding:8px;text-align:left;">Amount</th>';
                html += '<th style="padding:8px;text-align:left;">Sender</th>';
                html += '<th style="padding:8px;text-align:left;">Recipient</th>';
                html += '<th style="padding:8px;text-align:left;">Hash</th>';
                html += '</tr>';

                // "Pending" alone conflates two different situations. A main-pool
                // transaction has not reached a block yet and still might not. An
                // escrow transaction is already confirmed on-chain and only waits
                // for its settlement height, so seeing it listed next to a hash
                // that DETS reports as confirmed_db is expected, not a fault.
                // Returns [text, color]; the caller escapes both.
                function statusOf(tx) {
                    const quiet = 'var(--quiet)';
                    if (tx.pool === 'escrow') {
                        return [tx.maturesAt
                            ? 'Confirmed · settles at #' + tx.maturesAt
                            : 'Confirmed · awaiting settlement', quiet];
                    }
                    if (tx.pool === 'multisig') {
                        // A co-signature: say which transfer it approves, so an
                        // owner with several pending transfers can tell whether
                        // the signatures landed on the same one.
                        if (tx.approves) {
                            return ['Signature for ' + tx.approves.substring(0, 12) + '…', quiet];
                        }
                        // A main transaction: show the progress. The transfer
                        // itself never counts as one of its own approvals, so
                        // "0 of 2" on a transaction you submitted is correct.
                        if (tx.required) {
                            const done = tx.approvals || 0;
                            return [done + ' of ' + tx.required + ' signatures', done >= tx.required ? '#31633e' : '#815419'];
                        }
                        return ['Awaiting co-signers', quiet];
                    }
                    return ['Awaiting block', quiet];
                }

                for (const tx of res.transactions) {
                    const poolColor = tx.pool === 'main' ? 'var(--clay)' : (tx.pool === 'escrow' ? '#815419' : '#93353e');
                    html += '<tr style="border-bottom:1px solid var(--cream);">';
                    const status = statusOf(tx);
                    html += '<td style="padding:8px;color:' + escapeHtml(poolColor) + ';">' + escapeHtml(tx.pool.toUpperCase()) + '</td>';
                    html += '<td style="padding:8px;color:' + escapeHtml(status[1]) + ';">' + escapeHtml(status[0]) + '</td>';
                    html += '<td style="padding:8px;">' + escapeHtml(tx.amount.toFixed(8)) + ' QWD</td>';
                    html += '<td style="padding:8px;font-family:monospace;font-size:10px;">' + escapeHtml(tx.sender.substring(0, 12)) + '...</td>';
                    html += '<td style="padding:8px;font-family:monospace;font-size:10px;">' + escapeHtml(tx.recipient.substring(0, 12)) + '...</td>';
                    html += '<td style="padding:8px;font-family:monospace;font-size:10px;word-break:break-all;">' + escapeHtml(tx.hash) + '</td>';
                    html += '</tr>';
                }

                html += '</table></div>';
                pendingList.innerHTML = html;
                showMessage('Pending transactions refreshed');
            } catch (e) {
                showMessage('Failed to load pending: ' + e.message, 'error');
            }
        }

        // History
        async function refreshHistory(before = '0') {
            try {
                const res = await api('/api/history?before=' + encodeURIComponent(before));
                if (res.error) {
                    showMessage(res.error, 'error');
                    return;
                }

                const stakingHistory = document.getElementById('staking-history');
                if (before === '0') stakingHistory.replaceChildren();
                for (const row of res.history) {
                    const line = document.createElement('p');
                    line.textContent = 'Block ' + row.height + ' · ' + row.action + ' · ' + row.amount + ' QWD · delegated ' + row.delegated + (row.counterparty ? ' · ' + row.counterparty : '');
                    stakingHistory.appendChild(line);
                }
                if (!stakingHistory.childElementCount) stakingHistory.textContent = 'No staking events';
                const older = document.getElementById('older-staking');
                older.hidden = res.next === '0';
                older.onclick = () => refreshHistory(res.next);
                const historyList = document.getElementById('historyList');
                if (!res.transactions || res.transactions.length === 0) {
                    historyList.innerHTML = '<p style="color:var(--quiet);">No transactions found</p>';
                    return;
                }

                let html = '<div style="overflow-x:auto;">';
                html += '<table style="width:100%;border-collapse:collapse;font-size:12px;">';
                html += '<tr style="border-bottom:1px solid var(--line);">';
                html += '<th style="padding:8px;text-align:left;">Type</th>';
                html += '<th style="padding:8px;text-align:left;">Status</th>';
                html += '<th style="padding:8px;text-align:left;">Amount</th>';
                html += '<th style="padding:8px;text-align:left;">Address</th>';
                html += '<th style="padding:8px;text-align:left;">Height</th>';
                html += '<th style="padding:8px;text-align:left;">Hash</th>';
                html += '</tr>';

                // The history lists everything the account was ever party to,
                // which is NOT the same as everything that settled. "Confirmed"
                // here means the transaction is recorded on the chain; for an
                // escrow transfer the value moves later still, so that state
                // gets its own label rather than being folded into confirmed.
                const LOCATIONS = {
                    // Cancelled comes first because it is the state most easily
                    // mistaken for its opposite: the transaction IS on the
                    // chain, so everything except the value transfer looks
                    // like a completed one.
                    cancelled:               ['Cancelled · not transferred', '#93353e'],
                    expired:                 ['Expired · not enough signatures or funds', '#93353e'],
                    confirmed_db:            ['Confirmed',                       '#31633e'],
                    'confirmed_db+escrow':   ['Confirmed · not settled',         '#815419'],
                    'confirmed_db+multisig': ['Confirmed · needs signatures',    '#815419'],
                    pool_db:                 ['In pool',                         '#815419'],
                    memory_main:             ['Pending',                         '#815419'],
                    memory_escrow:           ['Escrow, not settled',             '#815419'],
                    memory_multisign:        ['Awaiting signatures',             '#815419']
                };
                // Returns [text, color]; the caller escapes both.
                function historyStatus(tx) {
                    return LOCATIONS[tx.location] || [tx.location || 'unknown', 'var(--quiet)'];
                }

                for (const tx of res.transactions) {
                    const typeColor = tx.type === 'sent' ? '#93353e' : '#31633e';
                    const typeSign = tx.type === 'sent' ? '-' : '+';
                    const addr = tx.type === 'sent' ? tx.recipient : tx.sender;
                    html += '<tr style="border-bottom:1px solid var(--cream);">';
                    const status = historyStatus(tx);
                    const shortAddr = addr ? addr.substring(0, 16) + '...' : '-';
                    html += '<td style="padding:8px;color:' + escapeHtml(typeColor) + ';">' + escapeHtml(tx.type.toUpperCase()) + '</td>';
                    html += '<td style="padding:8px;"><span style="color:' + escapeHtml(status[1]) + ';">' + escapeHtml(status[0]) + '</span></td>';
                    html += '<td style="padding:8px;color:' + escapeHtml(typeColor) + ';">' + escapeHtml(typeSign + tx.amount.toFixed(8)) + ' QWD</td>';
                    html += '<td style="padding:8px;font-family:monospace;font-size:10px;">' + escapeHtml(shortAddr) + '</td>';
                    html += '<td style="padding:8px;">' + escapeHtml(tx.height) + '</td>';
                    html += '<td style="padding:8px;font-family:monospace;font-size:10px;word-break:break-all;">' + escapeHtml(tx.hash) + '</td>';
                    html += '</tr>';
                }

                html += '</table></div>';
                historyList.innerHTML = html;
                showMessage('History refreshed');
            } catch (e) {
                showMessage('Failed to load history: ' + e.message, 'error');
            }
        }

        // Search details
        async function searchDetails() {
            const query = document.getElementById('searchQuery').value;
            if (!query) {
                showMessage('Please enter a search query', 'error');
                return;
            }

            try {
                const res = await api('/api/details?hash=' + encodeURIComponent(query));
                if (res.error) {
                    showMessage(res.error, 'error');
                    document.getElementById('detailsResult').style.display = 'none';
                } else {
                    document.getElementById('detailsResult').style.display = 'block';

                    let content = 'Type: ' + res.type + '\n\n';

                    if (res.type === 'account') {
                        content += 'Address: ' + res.address + '\n';
                        content += 'Balance: ' + res.balance.toFixed(8) + ' QWD\n';
                        content += 'Transaction Delay: ' + res.transactionDelay + ' blocks\n';
                        content += 'Multi-Sig Required: ' + res.multiSignNumber + '\n';
                        content += 'Total Sent: ' + res.sentCount + ' transactions\n';
                        content += 'Total Received: ' + res.receivedCount + ' transactions\n';

                        if (res.transactions && res.transactions.length > 0) {
                            content += '\n--- Recent Transactions ---\n';
                            for (const tx of res.transactions) {
                                const sign = tx.type === 'sent' ? '-' : '+';
                                const addr = tx.type === 'sent' ? tx.recipient : tx.sender;
                                content += '\n[' + tx.type.toUpperCase() + '] ' + sign + tx.amount.toFixed(8) + ' QWD\n';
                                content += '  ' + (tx.type === 'sent' ? 'To: ' : 'From: ') + addr + '\n';
                                content += '  Height: ' + tx.height + ' | Hash: ' + tx.hash + '\n';
                            }
                        }
                    } else {
                        if (res.execution) {
                            content += 'Execution: ' + res.execution + (res.reason ? ' — ' + res.reason : '') + '\n';
                        }
                        if (res.location) {
                            content += 'Location: ' + res.location + '\n\n';
                        }
                        content += res.data || JSON.stringify(res, null, 2);
                    }

                    document.getElementById('detailsContent').textContent = content;
                }
            } catch (e) {
                showMessage('Search failed: ' + e.message, 'error');
            }
        }

        // Check wallet info on load
        async function checkWallet() {
            try {
                const res = await api('/api/wallet/info');
                if (res.loaded) {
                    walletLoaded = true;
                    document.getElementById('walletInfoCard').style.display = 'block';
                    document.getElementById('walletDetails').innerHTML = '<p class="wallet-info">Address: ' + escapeHtml(res.address) + '</p><p class="wallet-info">Encryption: ' + escapeHtml(res.sigName) + ' / ' + escapeHtml(res.sigName2) + '</p>';
                    // Update encryption status in vote panel
                    document.getElementById('currentPrimary').textContent = res.sigName || 'Unknown';
                    document.getElementById('currentSecondary').textContent = res.sigName2 || 'Unknown';
                }
            } catch (e) {
                console.error('Failed to check wallet:', e);
            }
        }

        // fillSchemeChoices: the replacement schemes the node accepts, as the
        // options of a select; the choice made stays while it is still offered.
        function fillSchemeChoices(id, names) {
            const sel = document.getElementById(id);
            if (!sel || !Array.isArray(names)) return;
            const keep = sel.value;
            sel.textContent = '';
            names.forEach(n => {
                const o = document.createElement('option');
                o.value = n;
                o.textContent = n;
                sel.appendChild(o);
            });
            if (names.includes(keep)) sel.value = keep;
        }

        async function updateEncryptionStatus() {
            try {
                const res = await api('/api/encryption-status');
                document.getElementById('currentPrimary').textContent = res.primaryName || 'Unknown';
                document.getElementById('currentSecondary').textContent = res.secondaryName || 'Unknown';

                const primaryStatus = document.getElementById('primaryPausedStatus');
                if (res.primaryPaused) {
                    primaryStatus.textContent = 'PAUSED';
                    primaryStatus.style.color = '#93353e';
                } else {
                    primaryStatus.textContent = 'Active';
                    primaryStatus.style.color = '#31633e';
                }

                const secondaryStatus = document.getElementById('secondaryPausedStatus');
                if (res.secondaryPaused) {
                    secondaryStatus.textContent = 'PAUSED';
                    secondaryStatus.style.color = '#93353e';
                } else {
                    secondaryStatus.textContent = 'Active';
                    secondaryStatus.style.color = '#31633e';
                }

                document.getElementById('primaryPubKeyLen').textContent = res.primaryPubKeyLength || '-';
                document.getElementById('primarySigLen').textContent = res.primarySignatureLength || '-';
                document.getElementById('secondaryPubKeyLen').textContent = res.secondaryPubKeyLength || '-';
                document.getElementById('secondarySigLen').textContent = res.secondarySignatureLength || '-';

                if (res.votingWindow !== undefined) {
                    document.getElementById('encVotingWindow').textContent = res.votingWindow;
                }
                fillSchemeChoices('newPrimaryEncryption', res.primaryChoices);
                fillSchemeChoices('newSecondaryEncryption', res.secondaryChoices);

                // No auto-disable — user has full manual control over encryption choice
            } catch (e) {
                console.error('Failed to update encryption status:', e);
            }
        }

        // Escrow functions
        async function modifyAccount() {
            const escrowDelay = parseInt(document.getElementById('escrowDelay').value) || 0;
            const multiSigNumber = parseInt(document.getElementById('multiSigNumber').value) || 0;
            const multiSigAddresses = document.getElementById('multiSigAddresses').value;

            try {
                const res = await apiSigned('/api/escrow/modify', {
                    escrowDelay,
                    multiSigNumber,
                    multiSigAddresses
                });
                if (res.error) {
                    showMessage(res.error, 'error');
                } else {
                    showMessage((res.message || 'Policy sent.') + ' Hash: ' + res.txHash);
                }
            } catch (e) {
                showMessage('Modify account failed: ' + e.message, 'error');
            }
        }

        async function cancelPendingPolicy() {
            try {
                const res = await apiSigned('/api/escrow/cancel-pending', {});
                if (res.error) {
                    showMessage(res.error, 'error');
                } else {
                    showMessage(res.message + ' Hash: ' + res.txHash);
                }
            } catch (e) {
                showMessage('Cancel pending policy failed: ' + e.message, 'error');
            }
        }

        // Smart Contract functions
        let scParsedABI = [];
        let scFunctionSignatures = {};

        function parseABI() {
            const abiText = document.getElementById('scABI').value.trim();
            if (!abiText) {
                showMessage('Please paste ABI JSON first', 'error');
                return;
            }
            try {
                const abi = JSON.parse(abiText);
                scParsedABI = abi;
                const select = document.getElementById('scFunctionSelect');
                select.innerHTML = '<option value="">-- Select Function --</option>';
                scFunctionSignatures = {};

                for (const item of abi) {
                    if (item.type !== 'function' || !item.name) continue;
                    const inputTypes = (item.inputs || []).map(i => i.type).join(',');
                    const outputTypes = (item.outputs || []).map(o => o.type).join(',');
                    const sig = item.name + '(' + inputTypes + ')';
                    const display = sig + (outputTypes ? '=' + outputTypes : '');
                    const inputNames = (item.inputs || []).map(i => i.type + ' ' + i.name).join(', ');

                    scFunctionSignatures[display] = { signature: sig, inputs: item.inputs || [], inputNames: inputNames };
                    const opt = document.createElement('option');
                    opt.value = display;
                    opt.textContent = display;
                    select.appendChild(opt);
                }
                showMessage('ABI parsed: ' + Object.keys(scFunctionSignatures).length + ' functions found');
            } catch (e) {
                showMessage('Invalid ABI JSON: ' + e.message, 'error');
            }
        }

        function onFunctionSelected() {
            const selected = document.getElementById('scFunctionSelect').value;
            if (selected && scFunctionSignatures[selected]) {
                const info = scFunctionSignatures[selected];
                document.getElementById('scInputParams').placeholder = info.inputNames || 'No parameters';
            }
        }

        async function encodeInputData() {
            const selected = document.getElementById('scFunctionSelect').value;
            if (!selected) {
                showMessage('Please select a function first', 'error');
                return;
            }

            // Extract function signature (part before '=') like Qt GUI does
            const signature = selected.split('=')[0];
            const paramsStr = document.getElementById('scInputParams').value.trim();

            try {
                const res = await api('/api/smartcontract/selector', 'POST', { signature });
                let encoded = res.selector;

                if (paramsStr) {
                    const params = paramsStr.split(',').map(s => s.trim());
                    for (let i = 0; i < params.length; i++) {
                        let p = params[i];
                        // Strip 0x prefix for address check
                        const stripped = p.startsWith('0x') ? p.slice(2) : p;
                        if (/^qwd/i.test(p)) {
                            // An address parameter goes into the call data as bytes; this
                            // page does not decode the qwd2… text form.
                            showMessage('Write an address parameter as 0x and its 40 hex digits, not as qwd2…', 'error');
                            return;
                        }
                        if (stripped.length === 40 && /^[0-9a-fA-F]+$/.test(stripped)) {
                            // address (20 bytes) - left-pad to 32 bytes
                            encoded += stripped.toLowerCase().padStart(64, '0');
                        } else if (p.startsWith('0x')) {
                            // hex number - left-pad to 32 bytes
                            encoded += p.slice(2).padStart(64, '0');
                        } else if ((p.startsWith('"') && p.endsWith('"')) || (p.startsWith("'") && p.endsWith("'"))) {
                            // string - encode like Qt: chunk count + zero + right-padded string
                            const str = p.slice(1, -1);
                            const strHex = Array.from(new TextEncoder().encode(str)).map(b => b.toString(16).padStart(2, '0')).join('');
                            const chunks = Math.ceil(strHex.length / 64) || 1;
                            encoded += int64ToHex32(chunks);
                            encoded += '0'.repeat(64);
                            encoded += strHex.padEnd(chunks * 64, '0');
                        } else {
                            // decimal integer (int64) - encode as big-endian uint64 in last 8 bytes of 32-byte slot
                            encoded += int64ToHex32(parseInt(p, 10));
                        }
                    }
                }

                document.getElementById('scInputData').value = encoded;
                showMessage('Input data encoded');
            } catch (e) {
                showMessage('Encoding failed: ' + e.message, 'error');
            }
        }

        // Encode int64 as 32-byte hex (big-endian uint64 in last 8 bytes, matching Go GetInt64ToBytesSC)
        function int64ToHex32(value) {
            const buf = new ArrayBuffer(8);
            const view = new DataView(buf);
            if (value < 0) {
                // For negative: write as int64 big-endian (two's complement handled by DataView)
                view.setBigInt64(0, BigInt(value), false);
            } else {
                view.setBigUint64(0, BigInt(value), false);
            }
            const hex8 = Array.from(new Uint8Array(buf)).map(b => b.toString(16).padStart(2, '0')).join('');
            return '0'.repeat(48) + hex8;
        }

        async function callSmartContract() {
            const address = document.getElementById('scAddress').value.trim(); // qwd2… or 0x…: the server reads it
            const inputData = document.getElementById('scInputData').value.trim().replace(/^0x/i, '');

            if (!address) {
                showMessage('Please enter contract address', 'error');
                return;
            }

            try {
                const res = await api('/api/smartcontract/call', 'POST', { address, inputData, abi: document.getElementById('scABI').value });
                if (res.error) {
                    showMessage(res.error, 'error');
                    document.getElementById('scResult').value = 'Error: ' + res.error;
                    document.getElementById('scOutput').value = '';
                } else {
                    document.getElementById('scResult').value = res.result || '';
                    document.getElementById('scOutput').value = res.output || '';
                    showMessage('Contract called successfully');
                }
            } catch (e) {
                showMessage('Contract call failed: ' + e.message, 'error');
            }
        }

        function prepareContractTx() {
            const address = document.getElementById('scAddress').value.trim(); // qwd2… or 0x…: the server reads it
            const inputData = document.getElementById('scInputData').value.trim().replace(/^0x/i, '');
            if (!address || !inputData) {
                showMessage('Please enter address and encode input data first', 'error');
                return;
            }
            reviewContractTransaction(address, inputData);
        }

        function reviewContractTransaction(address, data) {
            document.getElementById('recipientAddress').value = address;
            document.getElementById('sendAmount').value = '0';
            document.getElementById('smartContractData').value = data;
            document.getElementById('sendLockedAmount').value = '0';
            document.getElementById('releasePerBlock').value = '0';
            document.getElementById('delegatedAccountForLocking').value = '1';
            document.getElementById('multiSigTxHash').value = '';
            showTab('send');
            document.getElementById('recipientAddress').focus();
            showMessage(address === '0' ? 'Contract deployment ready for review.' : 'Contract interaction ready for review.');
        }

        async function compileContract() {
            const code = document.getElementById('scSourceCode').value;
            if (!code.trim()) {
                showMessage('Please enter Solidity source code', 'error');
                return;
            }

            const compile = document.getElementById('scCompile');
            const deploy = document.getElementById('scDeploy');
            const output = document.getElementById('scBytecode');
            const status = document.getElementById('scCompileStatus');
            compile.disabled = deploy.disabled = output.readOnly = true;
            status.textContent = 'Compiling…';
            output.value = '';
            try {
                const res = await api('/api/smartcontract/compile', 'POST', { code });
                if (res.error) throw new Error(res.error);
                if (!/^(?:[0-9a-f]{2})+$/i.test(res.bytecode || '')) {
                    throw new Error('The compiler returned no deployable bytecode.');
                }
                if (document.getElementById('scSourceCode').value !== code) {
                    status.textContent = 'Source changed during compilation. Compile again.';
                    return;
                }
                output.value = res.bytecode;
                if (res.abi) {
                    document.getElementById('scABI').value = res.abi;
                    parseABI();
                }
                status.textContent = 'Compiled ' + (res.bytecode.length / 2) + ' bytes of creation bytecode.' +
                    (res.warning ? ' ' + res.warning : '');
            } catch (e) {
                status.textContent = 'Compilation failed: ' + e.message;
            } finally {
                compile.disabled = deploy.disabled = output.readOnly = false;
            }
        }

        function deployContract() {
            const bytecode = document.getElementById('scBytecode').value.trim().replace(/^0x/i, '');
            if (!/^(?:[0-9a-f]{2})+$/i.test(bytecode)) {
                showMessage('Compile the contract or paste creation bytecode as complete hex bytes.', 'error');
                document.getElementById('scBytecode').focus();
                return;
            }
            reviewContractTransaction('0', bytecode);
        }

        // DEX functions
        async function refreshTokens() {
            try {
                const res = await api('/api/dex/tokens');
                const select = document.getElementById('dexTokenSelect');
                if (res.error) throw new Error(res.error);
                const previous = select.value;
                select.innerHTML = '<option value="">-- Select Token --</option>';
                if (res.tokens) {
                    for (const [addr, info] of Object.entries(res.tokens)) {
                        const opt = document.createElement('option');
                        // The node lists tokens under 40 bare hex digits; a DEX
                        // route reads an address as typed, so: 0x and the digits.
                        opt.value = '0x' + addr;
                        const tokenName = info.name || info.symbols || 'Unknown';
                        opt.textContent = tokenName + ' (0x' + addr + ')';
                        select.appendChild(opt);
                    }
                }
                select.value = previous;
                if (!select.value) select.selectedIndex = 0;
                updateDexToken();
            } catch (e) {
                showMessage('Failed to refresh tokens: ' + e.message, 'error');
            }
        }

        function copyTokenAddress() {
            const addr = document.getElementById('dexTokenSelect').value;
            if (!addr) {
                showMessage('No token selected', 'error');
                return;
            }
            navigator.clipboard.writeText(addr).then(() => {
                showMessage('Token address copied: ' + addr);
            }).catch(() => {
                showMessage('Failed to copy address', 'error');
            });
        }

        let dexRequest = 0;
        let dexRefreshTimer;
        async function updateDexToken(background = false) {
            clearTimeout(dexRefreshTimer);
            const request = ++dexRequest;
            const tokenAddr = document.getElementById('dexTokenSelect').value;
            const price = document.getElementById('dexSpotPrice');
            const holdings = document.getElementById('dexHoldings');
            const pool = document.getElementById('dexPoolInfo');
            if (price.dataset.token !== tokenAddr) {
                price.dataset.token = tokenAddr;
                price.textContent = tokenAddr ? 'Loading…' : 'Select a token';
                holdings.textContent = pool.textContent = '';
            }
            if (!tokenAddr || document.hidden || !document.getElementById('panel-dex').classList.contains('active')) return;
            try {
                const res = await api('/api/dex/info?token=' + encodeURIComponent(tokenAddr), 'GET', null, background);
                if (request !== dexRequest) return;
                if (res.error) throw new Error(res.error);
                price.textContent = res.spotPriceLine || 'Price unavailable';
                if (res.holdings) {
                    holdings.textContent = [res.holdings.shareLine, res.holdings.tokenBalanceError || (res.holdings.tokenBalance === undefined ? '' : 'Token balance: ' + res.holdings.tokenBalance), res.addLiquidityNote, res.firstDepositNote].filter(Boolean).join(' · ');
                }
                if (res.pool) {
                    const pre = document.createElement('pre');
                    pre.textContent = JSON.stringify(res.pool, null, 2);
                    pool.replaceChildren(pre);
                }
            } catch (e) {
                if (request !== dexRequest) return;
                price.textContent = 'Price unavailable';
                holdings.textContent = e.message;
                pool.textContent = '';
            } finally {
                if (request === dexRequest) dexRefreshTimer = setTimeout(() => updateDexToken(true), 10000);
            }
        }
        document.addEventListener('visibilitychange', () => {
            if (!document.hidden && document.getElementById('panel-dex').classList.contains('active')) updateDexToken();
        });

        async function liquidityShares(token, text) {
    const value = text.trim();
    if (/^[1-9][0-9]*$/.test(value)) return value;
    if (!/^(100|[1-9][0-9]?)%$/.test(value)) throw new Error('Enter whole shares or a percentage from 1% to 100%.');
    const info = await api('/api/dex/info?token=' + encodeURIComponent(token));
    const burn = BigInt(info.holdings.providerShares) * BigInt(value.slice(0, -1)) / 100n;
    if (burn === 0n) throw new Error('That percentage rounds to zero shares.');
    return burn.toString();
}
        function setDexOperation(operation) {
            for (const element of document.querySelectorAll('[data-dex-modes]')) {
                element.hidden = !element.dataset.dexModes.split(' ').includes(operation);
            }
            document.querySelector('label[for="dexTokenAmount"]').textContent =
                operation === 'trade' ? 'Token amount' : 'Token amount (maximum for adding liquidity)';
        }

        window.addEventListener('pageshow', () => {
            setDexOperation(document.querySelector('input[name="dexOperation"]:checked').value);
        });

        async function executeDexOperation() {
            const tokenAddr = document.getElementById('dexTokenSelect').value;
            const operation = document.querySelector('input[name="dexOperation"]:checked').value;
            const tokenAmount = document.getElementById('dexTokenAmount').value.trim();
            const qwdAmount = document.getElementById('dexQwdAmount').value.trim();

            if (!tokenAddr) {
                showMessage('Please select a token', 'error');
                return;
            }

            try {
                const args = operation === 'withdrawShares'
                    ? { shares: await liquidityShares(tokenAddr, document.getElementById('dex-shares').value) }
                    : { tokenAmount, qwdAmount };
                await apiSigned('/api/dex/execute', { tokenAddress: tokenAddr, operation, ...args });
            } catch (e) {
                showMessage('DEX operation failed: ' + e.message, 'error');
            }
        }

        async function buyToken() {
            const tokenAddr = document.getElementById('dexTokenSelect').value;
            const tokenAmount = document.getElementById('dexTokenAmount').value.trim();

            if (!tokenAddr || !(Number(tokenAmount) > 0)) {
                showMessage('Select token and enter amount', 'error');
                return;
            }

            try {
                await apiSigned('/api/dex/trade', {
                    tokenAddress: tokenAddr,
                    action: 'buy',
                    amount: tokenAmount,
                    limit: document.getElementById('dexLimit').value.trim()
                });
            } catch (e) {
                showMessage('Buy failed: ' + e.message, 'error');
            }
        }

        async function sellToken() {
            const tokenAddr = document.getElementById('dexTokenSelect').value;
            const tokenAmount = document.getElementById('dexTokenAmount').value.trim();

            if (!tokenAddr || !(Number(tokenAmount) > 0)) {
                showMessage('Select token and enter amount', 'error');
                return;
            }

            try {
                await apiSigned('/api/dex/trade', {
                    tokenAddress: tokenAddr,
                    action: 'sell',
                    amount: tokenAmount,
                    limit: document.getElementById('dexLimit').value.trim()
                });
            } catch (e) {
                showMessage('Sell failed: ' + e.message, 'error');
            }
        }

        // Logs functionality
        let logOffset = 0;
        const logLimit = 200;
        let logTotalLines = 0;

        async function loadLogFiles() {
            try {
                const res = await api('/api/logs/files');
                const select = document.getElementById('logFileSelect');
                select.innerHTML = '<option value="">Today\'s Log</option>';
                if (res.files) {
                    for (const file of res.files) {
                        const opt = document.createElement('option');
                        opt.value = file;
                        opt.textContent = file;
                        select.appendChild(opt);
                    }
                }
            } catch (e) {
                console.error('Failed to load log files:', e);
            }
        }

        async function loadLogs() {
            const file = document.getElementById('logFileSelect').value;
            const filter = document.getElementById('logFilter').value;

            try {
                let url = '/api/logs?offset=' + logOffset + '&limit=' + logLimit;
                if (file) url += '&file=' + encodeURIComponent(file);
                if (filter) url += '&filter=' + encodeURIComponent(filter);

                const res = await api(url);
                if (res.error) {
                    document.getElementById('logContent').innerHTML = '<span style="color:#93353e;">Error: ' + escapeHtml(res.error) + '</span>';
                    return;
                }

                logTotalLines = res.totalLines || 0;
                const lines = res.lines || [];

                document.getElementById('logInfo').textContent =
                    'File: ' + (res.file || 'unknown') + ' | Total: ' + logTotalLines + ' lines' +
                    (res.filter ? ' | Filter: "' + res.filter + '"' : '');

                const startLine = Math.max(0, logTotalLines - logOffset - lines.length);
                const endLine = logTotalLines - logOffset;
                document.getElementById('logPageInfo').textContent =
                    'Showing lines ' + (startLine + 1) + '-' + endLine + ' of ' + logTotalLines;

                if (lines.length === 0) {
                    const none = 'No logs found' + (filter ? ' matching "' + filter + '"' : '');
                    document.getElementById('logContent').innerHTML = '<span style="color:var(--quiet);">' + escapeHtml(none) + '</span>';
                    return;
                }

                // Color code log lines
                let html = '';
                for (const line of lines) {
                    let color = 'var(--ink)';
                    if (line.includes('ERROR') || line.includes('error') || line.includes('fails') || line.includes('cannot')) {
                        color = '#93353e';
                    } else if (line.includes('WARNING') || line.includes('warning') || line.includes('WARN')) {
                        color = '#815419';
                    } else if (line.includes('success') || line.includes('SUCCESS') || line.includes('OK')) {
                        color = '#31633e';
                    } else if (line.includes('pubkey') || line.includes('PubKey') || line.includes('Pubkey')) {
                        color = 'var(--clay)';
                    } else if (line.includes('transaction') || line.includes('Transaction')) {
                        color = '#68446c';
                    }
                    html += '<div style="color:' + escapeHtml(color) + ';border-bottom:1px solid var(--cream);padding:2px 0;">' + escapeHtml(line) + '</div>';
                }
                document.getElementById('logContent').innerHTML = html;

            } catch (e) {
                document.getElementById('logContent').innerHTML = '<span style="color:#93353e;">Failed to load logs: ' + escapeHtml(e.message) + '</span>';
            }
        }

        function logsNewerPage() {
            logOffset = Math.max(0, logOffset - logLimit);
            loadLogs();
        }

        function logsOlderPage() {
            if (logOffset + logLimit < logTotalLines) {
                logOffset += logLimit;
                loadLogs();
            }
        }

        function clearLogFilter() {
            document.getElementById('logFilter').value = '';
            logOffset = 0;
            loadLogs();
        }

        // Initialize
        updateStats();
        checkWallet();
        updateEncryptionStatus();
        loadLogFiles();
        setInterval(updateStats, 1000);  // Every 1 seconds (was 1 second)
        setInterval(() => { if (walletLoaded) updateAccount(true); }, 3000);  // Every 3 seconds, not counted as use
        setInterval(updateEncryptionStatus, 10000);  // Every 10 seconds
