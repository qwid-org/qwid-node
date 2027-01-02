const API = window.location.pathname.replace(/\/+$/, '');
let refreshTimer = null;

// esc escapes a value for interpolation into HTML, both in text position and
// inside a double-quoted attribute.
//
// Every view below builds markup by string interpolation and assigns it with
// innerHTML, so any interpolated value that is not escaped is a script
// injection point. Today the API cannot deliver one — addresses and hashes are
// produced by hex-encoding fixed-size byte arrays, the search endpoint rejects
// anything that is not ^[0-9a-fA-F]+$, and every error string it returns is a
// constant. That is a property of the current handlers, not of this file, and
// one new endpoint that echoes its input would turn every sink here into a
// stored XSS. Escaping at the sink does not depend on that promise holding.
function esc(v) {
    if (v === undefined || v === null) return '';
    return String(v).replace(/[&<>"']/g, c => ({
        '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;'
    })[c]);
}

function formatTime(ts) {
    if (!ts) return '-';
    return new Date(ts * 1000).toLocaleString();
}

function timeAgo(ts) {
    if (!ts) return '-';
    const s = Math.floor(Date.now()/1000) - ts;
    if (s < 60) return s + 's ago';
    if (s < 3600) return Math.floor(s/60) + 'm ago';
    if (s < 86400) return Math.floor(s/3600) + 'h ago';
    return Math.floor(s/86400) + 'd ago';
}

function truncHash(h, n) {
    if (!h) return '-';
    n = n || 8;
    h = String(h);
    return h.substring(0, n) + '…' + h.substring(h.length - n);
}

function formatAmount(a) {
    if (a === undefined || a === null) return '0';
    const s = Number(a).toFixed(8).replace(/\.?0+$/, '') || '0';
    const parts = s.split('.');
    parts[0] = Number(parts[0]).toLocaleString('en-US');
    return parts.length > 1 ? parts[0] + '.' + parts[1] : parts[0];
}

function fmt2(a) {
    if (a === undefined || a === null) return '0';
    return Math.round(Number(a)).toLocaleString('en-US');
}

function locationBadge(loc) {
    if (!loc) return '';
    if (loc === 'confirmed_db') return '<span class="badge badge-confirmed">Confirmed</span>';
    if (loc.startsWith('pool') || loc.startsWith('memory')) return '<span class="badge badge-pool">Pending</span>';
    return '<span class="badge">' + esc(loc) + '</span>';
}

// statusBadge is a transaction's badge: "Confirmed" alone would hide that the
// contract it called failed.
function statusBadge(tx) {
    if (tx.executionStatus === 'failed') return '<span class="badge badge-sent">Failed</span>';
    return locationBadge(tx.location);
}

// txHeight names the block that carries the transaction. Without one (still
// pending, or a node that does not say) it is the height it was signed at.
function txHeight(tx) {
    if (tx.blockHeight === undefined) return {label: 'Signed at Height', html: esc(tx.height)};
    return {label: 'Block Height', html: '<a href="#/block/' + esc(tx.blockHeight) + '">' + esc(tx.blockHeight) + '</a>'};
}

async function api(path) {
    const resp = await fetch(API + path);
    if (!resp.ok) {
        const err = await resp.json().catch(() => ({error: 'Request failed'}));
        throw new Error(err.error || 'Request failed');
    }
    return resp.json();
}

function navigate(hash) { window.location.hash = hash; }

function doSearch() {
    const q = document.getElementById('searchInput').value.trim();
    if (!q) return;
    navigate('#/search/' + encodeURIComponent(q));
}

// --- Views ---

async function renderDashboard() {
    const c = document.getElementById('content');
    c.innerHTML = '<div class="loading">Loading dashboard…</div>';
    try {
        const [stats, blocksData, day] = await Promise.all([
            api('/api/stats'),
            api('/api/blocks?count=10'),
            api('/api/stats/daily').catch(() => null)
        ]);

        c.innerHTML = `
            <div class="card">
                <h3>Network Statistics</h3>
                <div class="stats-grid">
                    <div class="stat-item">
                        <div class="stat-label">Block Height</div>
                        <div class="stat-value accent">${esc(stats.height || 0)}</div>
                    </div>
                    <div class="stat-item">
                        <div class="stat-label">Max Height</div>
                        <div class="stat-value">${esc(stats.heightMax || 0)}</div>
                    </div>
                    ${day ? `
                    <div class="stat-item">
                        <div class="stat-label">Transactions, 24 h</div>
                        <div class="stat-value accent">${esc(day.transactions)}</div>
                    </div>
                    <div class="stat-item">
                        <div class="stat-label">Senders, 24 h</div>
                        <div class="stat-value">${esc(day.senders)}</div>
                    </div>
                    <div class="stat-item">
                        <div class="stat-label">Fees, 24 h (QWD)</div>
                        <div class="stat-value">${(Number(day.fees) / 1e8).toLocaleString('en-US', {maximumFractionDigits: 2})}</div>
                    </div>` : ''}
                    <div class="stat-item">
                        <div class="stat-label">Difficulty</div>
                        <div class="stat-value">${esc(stats.difficulty || 0)}</div>
                    </div>
                    <div class="stat-item">
                        <div class="stat-label">Pending TXs</div>
                        <div class="stat-value">${esc(stats.transactionsPending || 0)}</div>
                    </div>
                    <div class="stat-item">
                        <div class="stat-label">Syncing</div>
                        <div class="stat-value">${stats.syncing ? 'Yes' : 'No'}</div>
                    </div>
                    <div class="stat-item">
                        <div class="stat-label">Supply</div>
                        <div class="stat-value">${stats.supply ? fmt2(stats.supply) : '-'}</div>
                    </div>
                    <div class="stat-item">
                        <div class="stat-label">Total Staked</div>
                        <div class="stat-value accent">${stats.totalStaked ? formatAmount(stats.totalStaked) : '-'}</div>
                    </div>
                    <div class="stat-item">
                        <div class="stat-label">Active Validators</div>
                        <div class="stat-value">${esc(stats.activeValidators || 0)}</div>
                    </div>
                </div>
            </div>
            <div class="card">
                <h3>Latest Blocks</h3>
                <div class="table-scroll">
                <table>
                    <tr><th>Height</th><th>Hash</th><th>TXs</th><th>Producer</th><th>Attestations</th><th>Time</th></tr>
                    ${(blocksData.blocks || []).map(b => `
                        <tr>
                            <td><a href="#/block/${esc(b.height)}">${esc(b.height)}</a></td>
                            <td class="mono"><a class="truncate" href="#/block/${esc(b.height)}">${esc(truncHash(b.hash, 10))}</a></td>
                            <td>${esc(b.txCount || 0)}</td>
                            <td>${esc(b.producer || '-')}</td>
                            <td>${esc(b.attestations || 0)}</td>
                            <td>${timeAgo(b.timestamp)}</td>
                        </tr>
                    `).join('')}
                </table>
                </div>
                <div class="card-more">
                    <a href="#/blocks">View all blocks →</a>
                </div>
            </div>
        `;
    } catch(e) {
        c.innerHTML = '<div class="error-msg">Failed to load: ' + esc(e.message) + '</div>';
    }
}

let blocksPage = null;
async function renderBlocks() {
    const c = document.getElementById('content');
    c.innerHTML = '<div class="loading">Loading blocks…</div>';
    try {
        let url = '/api/blocks?count=20';
        if (blocksPage !== null) url += '&from=' + blocksPage;
        const data = await api(url);
        const blocks = data.blocks || [];
        const fromHeight = data.fromHeight;

        c.innerHTML = `
            <div class="card">
                <h3>Blocks</h3>
                <div class="table-scroll">
                <table>
                    <tr><th>Height</th><th>Hash</th><th>TXs</th><th>Producer</th><th>Attestations</th><th>Time</th></tr>
                    ${blocks.map(b => `
                        <tr>
                            <td><a href="#/block/${esc(b.height)}">${esc(b.height)}</a></td>
                            <td class="mono"><a class="truncate" href="#/block/${esc(b.height)}">${esc(truncHash(b.hash, 10))}</a></td>
                            <td>${esc(b.txCount || 0)}</td>
                            <td>${esc(b.producer || '-')}</td>
                            <td>${esc(b.attestations || 0)}</td>
                            <td>${timeAgo(b.timestamp)}</td>
                        </tr>
                    `).join('')}
                </table>
                </div>
                <div class="pagination">
                    <button type="button" data-page="${esc(fromHeight + 20)}" ${fromHeight + 20 > (data.fromHeight + 20) ? 'disabled' : ''}>Newer</button>
                    <button type="button" data-page="latest">Latest</button>
                    <button type="button" data-page="${esc(fromHeight - 20)}" ${fromHeight - 20 < 0 ? 'disabled' : ''}>Older</button>
                </div>
            </div>
        `;
    } catch(e) {
        c.innerHTML = '<div class="error-msg">Failed to load: ' + esc(e.message) + '</div>';
    }
}

async function renderBlock(height) {
    const c = document.getElementById('content');
    c.innerHTML = '<div class="loading">Loading block…</div>';
    try {
        const b = await api('/api/block?height=' + encodeURIComponent(height));
        const h = parseInt(height);

        c.innerHTML = `
            <div class="card">
                <h3>Block #${esc(b.height)}</h3>
                <div class="detail-row"><div class="detail-label">Height</div><div class="detail-value">${esc(b.height)}</div></div>
                <div class="detail-row"><div class="detail-label">Block Hash</div><div class="detail-value mono">${esc(b.hash)}</div></div>
                <div class="detail-row"><div class="detail-label">Previous Hash</div><div class="detail-value mono">${b.height > 0 ? '<a href="#/block/' + esc(h-1) + '">' + esc(b.previousHash) + '</a>' : esc(b.previousHash)}</div></div>
                <div class="detail-row"><div class="detail-label">Timestamp</div><div class="detail-value">${formatTime(b.timestamp)}</div></div>
                <div class="detail-row"><div class="detail-label">Difficulty</div><div class="detail-value">${esc(b.difficulty)}</div></div>
                <div class="detail-row"><div class="detail-label">Operator Account</div><div class="detail-value mono"><a href="#/account/${esc(b.operatorAccount)}">${esc(b.operatorAccount)}</a></div></div>
                <div class="detail-row"><div class="detail-label">Delegated Account</div><div class="detail-value mono"><a href="#/account/${esc(b.delegatedAccount)}">${esc(b.delegatedAccount)}</a></div></div>
                <div class="detail-row"><div class="detail-label">Merkle Root</div><div class="detail-value mono">${esc(b.merkleRoot)}</div></div>
                <div class="detail-row"><div class="detail-label">Supply</div><div class="detail-value">${fmt2(b.supply)} QWD</div></div>
                <div class="detail-row"><div class="detail-label">Block Fee</div><div class="detail-value">${formatAmount(b.blockFee)} QWD</div></div>
                <div class="detail-row"><div class="detail-label">Reward %</div><div class="detail-value">${(Number(b.rewardPercentage) / 10).toFixed(1)}%</div></div>
                ${Number(b.priceOracle) > 0 ? `<div class="detail-row"><div class="detail-label">Price Oracle</div><div class="detail-value">${formatAmount(b.priceOracle)} (fixed value, not a market price)</div></div>` : ''}
                <div class="detail-row"><div class="detail-label">Random Oracle</div><div class="detail-value">${esc(b.randOracle)}</div></div>
                <div class="detail-row"><div class="detail-label">Transactions</div><div class="detail-value">${esc(b.txCount)}</div></div>
            </div>
            ${b.txCount > 0 ? `
            <div class="card">
                <h3>Transactions (${esc(b.txCount)})</h3>
                <div class="tag-list">
                    ${(b.txHashes || []).map(tx => `<a class="tag" href="#/tx/${esc(tx)}">${esc(truncHash(tx, 8))}</a>`).join('')}
                </div>
            </div>` : ''}
            <div class="block-nav">
                <button type="button" data-nav="#/block/${esc(h-1)}" ${h <= 0 ? 'disabled' : ''}>← Previous Block</button>
                <button type="button" data-nav="#/block/${esc(h+1)}">Next Block →</button>
            </div>
        `;
    } catch(e) {
        c.innerHTML = '<div class="error-msg">Block not found: ' + esc(e.message) + '</div>';
    }
}

async function renderTx(hash) {
    const c = document.getElementById('content');
    c.innerHTML = '<div class="loading">Loading transaction…</div>';
    try {
        const tx = await api('/api/tx?hash=' + encodeURIComponent(hash));

        const at = txHeight(tx);
        let extra = '';
        if (tx.executionStatus === 'failed') {
            extra += `<div class="detail-row"><div class="detail-label">Failure</div><div class="detail-value breakall">${esc(tx.executionReason || 'no reason recorded')}. The fee was paid; the amount stayed with the sender.</div></div>`;
        }
        if (tx.optData) {
            extra += `<div class="detail-row"><div class="detail-label">Contract Data</div><div class="detail-value mono breakall">${esc(tx.optData)}</div></div>`;
        }
        if (tx.lockedAmount !== undefined) {
            extra += `<div class="detail-row"><div class="detail-label">Locked Amount</div><div class="detail-value">${formatAmount(tx.lockedAmount)} QWD</div></div>`;
            extra += `<div class="detail-row"><div class="detail-label">Release/Block</div><div class="detail-value">${formatAmount(tx.releasePerBlock)} QWD</div></div>`;
            extra += `<div class="detail-row"><div class="detail-label">Locking Account</div><div class="detail-value mono"><a href="#/account/${esc(tx.delegatedAccountForLocking)}">${esc(tx.delegatedAccountForLocking)}</a></div></div>`;
        }
        if (tx.escrowDelay) {
            extra += `<div class="detail-row"><div class="detail-label">Escrow Delay</div><div class="detail-value">${esc(tx.escrowDelay)} blocks</div></div>`;
        }
        if (tx.contractAddress) {
            extra += `<div class="detail-row"><div class="detail-label">Contract Address</div><div class="detail-value mono"><a href="#/account/${esc(tx.contractAddress)}">${esc(tx.contractAddress)}</a></div></div>`;
        }

        c.innerHTML = `
            <div class="card">
                <h3>Transaction Details</h3>
                <div class="detail-row"><div class="detail-label">Hash</div><div class="detail-value mono">${esc(tx.hash)}</div></div>
                <div class="detail-row"><div class="detail-label">Status</div><div class="detail-value">${statusBadge(tx)}</div></div>
                <div class="detail-row"><div class="detail-label">${at.label}</div><div class="detail-value">${at.html}</div></div>
                <div class="detail-row"><div class="detail-label">Timestamp</div><div class="detail-value">${formatTime(tx.timestamp)}</div></div>
                <div class="detail-row"><div class="detail-label">Sender</div><div class="detail-value mono"><a href="#/account/${esc(tx.sender)}">${esc(tx.sender)}</a></div></div>
                <div class="detail-row"><div class="detail-label">Recipient</div><div class="detail-value mono"><a href="#/account/${esc(tx.recipient)}">${esc(tx.recipient)}</a></div></div>
                <div class="detail-row"><div class="detail-label">Amount</div><div class="detail-value accent">${formatAmount(tx.amount)} QWD</div></div>
                <div class="detail-row"><div class="detail-label">Gas Price</div><div class="detail-value">${esc(tx.gasPrice)}</div></div>
                <div class="detail-row"><div class="detail-label">Gas Usage</div><div class="detail-value">${esc(tx.gasUsage)}</div></div>
                <div class="detail-row"><div class="detail-label">Nonce</div><div class="detail-value">${esc(tx.nonce)}</div></div>
                <div class="detail-row"><div class="detail-label">Chain ID</div><div class="detail-value">${esc(tx.chainId)}</div></div>
                ${extra}
            </div>
        `;
    } catch(e) {
        c.innerHTML = '<div class="error-msg">Transaction not found: ' + esc(e.message) + '</div>';
    }
}

// verifiedSourceHtml is the source card of a contract's page. The source is
// its author's text: every value goes through esc.
function verifiedSourceHtml(v) {
    if (!v) return '';
    return `
        <div class="card">
            <h3>Contract Source</h3>
            <div class="detail-row"><div class="detail-label">Contract</div><div class="detail-value">${esc(v.name)} <span class="badge badge-confirmed">Source verified</span></div></div>
            <div class="detail-row"><div class="detail-label">Compiler</div><div class="detail-value">solc ${esc(v.compiler)} (${esc(v.settings)})</div></div>
            <div class="detail-row"><div class="detail-label">Deployed In</div><div class="detail-value mono"><a href="#/tx/${esc(v.deployment)}">${esc(v.deployment)}</a></div></div>
            ${v.constructorArgs ? `<div class="detail-row"><div class="detail-label">Constructor Arguments</div><div class="detail-value mono">${esc(v.constructorArgs)}</div></div>` : ''}
            <h3>Solidity</h3>
            <pre class="source">${esc(v.source)}</pre>
            <h3>ABI</h3>
            <pre class="source">${esc(JSON.stringify(v.abi, null, 2))}</pre>
        </div>
    `;
}

async function renderAccount(addr) {
    const c = document.getElementById('content');
    c.innerHTML = '<div class="loading">Loading account…</div>';
    try {
        const acc = await api('/api/account?address=' + encodeURIComponent(addr));

        let sourceHtml = '';
        if (acc.hasSource) {
            try {
                sourceHtml = verifiedSourceHtml(await api('/api/source?address=' + encodeURIComponent(acc.address)));
            } catch(e) {
                sourceHtml = '<div class="card"><h3>Contract Source</h3>The source could not be loaded: ' + esc(e.message) + '</div>';
            }
        }

        let stakingHtml = '';
        if (acc.stakingDetails && acc.stakingDetails.length > 0) {
            stakingHtml = `
                <div class="card">
                    <h3>Staking Details</h3>
                    <table>
                        <tr><th>Delegated Account</th><th>Staked</th><th>Rewards</th></tr>
                        ${acc.stakingDetails.map(s => `
                            <tr>
                                <td>${esc(s.delegatedAccount)} <span class="mono">(<a href="#/account/${esc(s.delegatedAddress)}">${esc(truncHash(s.delegatedAddress, 8))}</a>)</span></td>
                                <td>${formatAmount(s.staked)} QWD</td>
                                <td>${esc(s.rewardsLine)}</td>
                            </tr>
                        `).join('')}
                    </table>
                </div>
            `;
        }

        let txHtml = '';
        if (acc.transactions && acc.transactions.length > 0) {
            txHtml = `
                <div class="card">
                    <h3>Recent Transactions</h3>
                    <div class="table-scroll">
                    <table>
                        <tr><th>Type</th><th>Hash</th><th>Counterparty</th><th>Amount</th><th>Height</th><th>Time</th></tr>
                        ${acc.transactions.map(tx => {
                            const isSent = tx.type === 'sent';
                            const counterparty = isSent ? tx.recipient : tx.sender;
                            return `<tr>
                                <td><span class="badge ${isSent ? 'badge-sent' : 'badge-received'}">${esc(tx.type)}</span>${tx.executionStatus === 'failed' ? ' ' + statusBadge(tx) : ''}</td>
                                <td class="mono"><a class="truncate" href="#/tx/${esc(tx.hash)}">${esc(truncHash(tx.hash, 6))}</a></td>
                                <td class="mono"><a class="truncate" href="#/account/${esc(counterparty)}">${esc(truncHash(counterparty, 6))}</a></td>
                                <td>${formatAmount(tx.amount)} QWD</td>
                                <td>${txHeight(tx).html}</td>
                                <td>${tx.timestamp ? timeAgo(tx.timestamp) : '-'}</td>
                            </tr>`;
                        }).join('')}
                    </table>
                    </div>
                </div>
            `;
        }

        c.innerHTML = `
            <div class="card">
                <h3>Account Details</h3>
                <div class="detail-row"><div class="detail-label">Address</div><div class="detail-value mono">${esc(acc.address)}</div></div>
                <div class="detail-row"><div class="detail-label">Balance</div><div class="detail-value accent">${formatAmount(acc.balance)} QWD</div></div>
                <div class="detail-row"><div class="detail-label">Staked</div><div class="detail-value">${formatAmount(acc.stakedAmount)} QWD</div></div>
                <div class="detail-row"><div class="detail-label">Locked</div><div class="detail-value">${formatAmount(acc.lockedAmount)} QWD</div></div>
                <div class="detail-row"><div class="detail-label">Rewards</div><div class="detail-value">${formatAmount(acc.rewardsAmount)} QWD</div></div>
                <div class="detail-row"><div class="detail-label">Total Holdings</div><div class="detail-value accent">${formatAmount(acc.totalHoldings)} QWD</div></div>
                <div class="detail-row"><div class="detail-label">Escrow Delay</div><div class="detail-value">${esc(acc.escrowDelay || 0)} blocks</div></div>
                <div class="detail-row"><div class="detail-label">Multi-Sig</div><div class="detail-value">${esc(acc.multiSignNumber || 0)}</div></div>
                <div class="detail-row"><div class="detail-label">Sent TXs</div><div class="detail-value">${esc(acc.sentCount || 0)}</div></div>
                <div class="detail-row"><div class="detail-label">Received TXs</div><div class="detail-value">${esc(acc.receivedCount || 0)}</div></div>
            </div>
            ${sourceHtml}
            ${stakingHtml}
            ${txHtml}
        `;
    } catch(e) {
        c.innerHTML = '<div class="error-msg">Account not found: ' + esc(e.message) + '</div>';
    }
}

async function renderValidatorStakers(id, after) {
    const c = document.getElementById('content');
    try {
        const page = await api('/api/validators/stakers?id=' + encodeURIComponent(id) + '&after=' + encodeURIComponent(after));
        const rows = page.stakers.map(row => `<tr><td><a href="#/account/${esc(row.address)}">${esc(row.address)}</a></td><td>${formatAmount(row.stake)} QWD</td><td>${esc(row.rewardsLine)}</td></tr>`).join('');
        c.innerHTML = `<h3>Stakers of delegated account ${esc(id)}</h3><table><tr><th>Address</th><th>Stake</th><th>Rewards</th></tr>${rows}</table>` +
            (page.next ? `<a href="#/validators/${esc(id)}/${esc(page.next)}">Next 200 stakers</a>` : '');
    } catch (e) { c.textContent = e.message; }
}

async function renderValidators() {
    const c = document.getElementById('content');
    c.innerHTML = '<div class="loading">Loading validators…</div>';
    try {
        const [vals, blockStats] = await Promise.all([
            api('/api/validators'),
            api('/api/validators/blocks?count=10')
        ]);

        const producerMap = {};
        (blockStats.producers || []).forEach(p => { producerMap[p.operatorAddress] = p; });

        const validators = (vals.validators || []).map(v => {
            const bp = producerMap[v.operatorAddress] || {};
            return { ...v, blocksProduced: bp.blocksProduced || 0, lastBlockTime: bp.lastBlockTime || 0 };
        });
        validators.sort((a, b) => b.totalStaked - a.totalStaked);

        c.innerHTML = `
            <div class="card">
                <h3>Staking Overview</h3>
                <div class="stats-grid">
                    <div class="stat-item">
                        <div class="stat-label">Total Staked</div>
                        <div class="stat-value accent">${formatAmount(vals.totalStaked)} QWD</div>
                    </div>
                    <div class="stat-item">
                        <div class="stat-label">Active Validators</div>
                        <div class="stat-value">${esc(vals.activeValidators || 0)}</div>
                    </div>
                    <div class="stat-item">
                        <div class="stat-label">Total Supply</div>
                        <div class="stat-value">${blockStats.supply ? fmt2(blockStats.supply) + ' QWD' : '-'}</div>
                    </div>
                    <div class="stat-item">
                        <div class="stat-label">Blocks Scanned</div>
                        <div class="stat-value">${esc(blockStats.blocksScanned || 0)}</div>
                    </div>
                </div>
            </div>
            <div class="card">
                <h3>Validators</h3>
                <div class="table-scroll">
                <table>
                    <tr><th>ID</th><th>Role</th><th>Operator</th><th>Total Staked</th><th>Stakers</th><th>Blocks (last ${esc(blockStats.blocksScanned || 100)})</th><th>Last Block</th><th>Status</th><th>Next Operator</th></tr>
                    ${validators.map(v => `
                        <tr>
                            <td>${esc(v.id)}</td>
                            <td>${v.role === 'validator' ? 'Validator' : v.role === 'attester' ? 'Attester' : '-'}</td>
                            <td class="mono"><a class="truncate" href="#/account/${esc(v.operatorAddress)}">${esc(truncHash(v.operatorAddress, 8))}</a></td>
                            <td>${formatAmount(v.totalStaked)} QWD</td>
                            <td><a href="#/validators/${esc(v.id)}">${esc(v.stakerCount)}</a></td>
                            <td>${esc(v.blocksProduced)}</td>
                            <td>${v.lastBlockTime ? timeAgo(v.lastBlockTime) : '-'}</td>
                            <td><span class="badge ${v.isOperational ? 'badge-confirmed' : 'badge-pool'}">${v.isOperational ? 'Active' : 'Inactive'}</span></td>
                            <td class="mono">${v.pendingOperatorFrom ? (/^0+$/.test(v.pendingOperatorAddressHex || '') ? 'none' : `<a class="truncate" href="#/account/${esc(v.pendingOperatorAddress)}">${esc(truncHash(v.pendingOperatorAddress, 8))}</a>`) + ` from block ${esc(v.pendingOperatorFrom)}` : '-'}</td>
                        </tr>
                    `).join('')}
                </table>
                </div>
            </div>
        `;
    } catch(e) {
        c.innerHTML = '<div class="error-msg">Failed to load validators: ' + esc(e.message) + '</div>';
    }
}

async function renderSearch(query) {
    const c = document.getElementById('content');
    c.innerHTML = '<div class="loading">Searching…</div>';
    try {
        const data = await api('/api/search?q=' + encodeURIComponent(query));
        switch(data.type) {
            case 'block': navigate('#/block/' + data.result.height); return;
            case 'transaction': navigate('#/tx/' + data.result.hash); return;
            case 'account': navigate('#/account/' + data.result.address); return;
        }
        // query comes straight from the URL fragment and is entirely
        // attacker-chosen — this is the one sink here that never passes
        // through the API at all.
        c.innerHTML = '<div class="error-msg">No results found for "' + esc(query) + '"</div>';
    } catch(e) {
        c.innerHTML = '<div class="error-msg">Not found: ' + esc(e.message) + '</div>';
    }
}

// --- Network view ---
//
// Figures of the newest blocks (/api/network), redrawn in place every few
// seconds. The charts are SVG built from attributes and classes only: the
// page's Content-Security-Policy allows no style="" attribute.

let ageTimer = null;
let netClockSkew = 0;   // server clock minus this browser's, seconds
let netBestTime = 0;

function ageText(sec) {
    if (!(sec >= 0)) return '-';
    if (sec < 120) return Math.floor(sec) + ' s';
    if (sec < 7200) return Math.floor(sec / 60) + ' min';
    return Math.floor(sec / 3600) + ' h';
}

function netNow() { return Date.now() / 1000 + netClockSkew; }

// paceClass grades a duration against the target block time.
function paceClass(sec, target) {
    if (!(sec > 0)) return 'none';
    if (sec <= 2 * target) return 'good';
    if (sec <= 4 * target) return 'warn';
    return 'bad';
}

function tickAge() {
    const el = document.getElementById('net-age');
    if (!el || !netBestTime) return;
    const age = Math.max(0, netNow() - netBestTime);
    el.textContent = ageText(age) + ' ago';
    el.className = 'stat-value pace-' + paceClass(age, Number(el.dataset.target) || 10);
}

// barChart draws one bar per block. value(b) is the bar's size, cls(b) its
// class, tip(b) its tooltip. With fromLowest the bars start a little below the
// smallest value instead of at zero, for a figure that moves by a few percent.
function barChart(blocks, value, cls, tip, fromLowest) {
    const W = 6, H = 60;
    const vals = blocks.map(b => Number(value(b)) || 0);
    const max = Math.max(1, ...vals);
    const low = Math.min(max, ...vals.filter(v => v > 0));
    const base = fromLowest ? Math.max(0, low - Math.max(1, (max - low) / 3)) : 0;
    const bars = blocks.map((b, i) => {
        const v = vals[i];
        const h = v > 0 ? Math.max(2, Math.round((v - base) / (max - base) * (H - 2))) : 0;
        return `<a href="#/block/${esc(b.height)}"><rect class="bar ${esc(cls(b))}" x="${i * W}" y="${H - h}" width="${W - 1}" height="${h}"><title>${esc(tip(b))}</title></rect></a>`;
    }).join('');
    return `<svg class="net-chart" viewBox="0 0 ${Math.max(1, blocks.length) * W} ${H}" preserveAspectRatio="none" role="img">${bars}</svg>`;
}

// nodeState grades a reporting node: online, late (silent for less than two
// minutes) or silent; 'none' for an account whose node reports nothing.
function nodeState(node) {
    if (!node) return 'none';
    if (node.online) return 'good';
    return node.ageSec < 120 ? 'warn' : 'bad';
}

// nodeMap draws the reporting nodes on the world outline (world.svg: x is
// longitude + 180, y is 90 - latitude). Nodes of one city fan out around it.
function nodeMap(producers, bestHeight) {
    const located = producers.filter(p => p.node && p.node.located);
    const places = {};
    located.forEach(p => { const k = p.node.lat + ',' + p.node.lon; (places[k] = places[k] || []).push(p); });
    const dots = Object.values(places).map(group => group.map((p, i) => {
        const n = p.node;
        let x = n.lon + 180, y = 90 - n.lat;
        if (group.length > 1) {
            const a = 2 * Math.PI * i / group.length;
            x += 3.4 * Math.cos(a); y += 3.4 * Math.sin(a);
        }
        const tip = 'Account ' + p.id + (n.name ? ' · ' + n.name : '') + ' · ' + [n.city, n.country].filter(Boolean).join(', ') +
            (n.online ? '' : ' · silent for ' + ageText(n.ageSec));
        return `<a href="#/validators/${esc(p.id)}"><circle class="node-dot pace-${nodeState(n)}" cx="${x.toFixed(1)}" cy="${y.toFixed(1)}" r="2.6"><title>${esc(tip)}</title></circle><text class="node-label" x="${x.toFixed(1)}" y="${y.toFixed(1)}" text-anchor="middle" dominant-baseline="central">${esc(p.id)}</text></a>`;
    }).join('')).join('');
    const reporting = producers.filter(p => p.node).length;
    const unplaced = reporting - located.length;
    const note = reporting === 0
        ? 'No node reports yet. An operator shows a node here by setting STATS_URL=' + window.location.origin + API + '/api/node-report in the node\'s ~/.qwid/.env.'
        : reporting + ' node' + (reporting === 1 ? '' : 's') + ' reporting' + (unplaced > 0 ? ', ' + unplaced + ' without a known place' : '') + '. A dot is placed at city level.';
    const ms = v => v > 0 ? esc(v) + ' ms' : v === 0 ? '&lt;1 ms' : '-';
    const rows = producers.filter(p => p.node).sort((a, b) => a.id - b.id).map(p => {
        const nd = p.node;
        const behind = Math.max(0, (bestHeight || 0) - nd.height);
        return `<tr>
                        <td><span class="dot pace-${nodeState(nd)}" title="${nd.online ? 'node online' : 'node silent for ' + esc(ageText(nd.ageSec))}"></span></td>
                        <td><a href="#/validators/${esc(p.id)}" title="delegated account ${esc(p.id)}">${esc(nd.name || p.id)}</a>${nd.syncing ? ' <span class="badge">syncing</span>' : ''}</td>
                        <td class="pace-${behind > 3 ? 'bad' : behind > 1 ? 'warn' : 'good'}">${esc(nd.height)}${behind ? ' (−' + behind + ')' : ''}</td>
                        <td>${esc(nd.peers)}</td>
                        <td>${ms(nd.latencyMs)}</td>
                        <td>${ms(nd.propagationMs)}</td>
                        <td>${esc(nd.version || '-')}</td>
                        <td>${nd.located ? esc([nd.city, nd.country].filter(Boolean).join(', ')) : '-'}</td>
                    </tr>`;
    }).join('');
    const table = rows ? `<div class="table-scroll net-nodes">
            <table class="net-table">
                <tr><th></th><th>Node</th><th>Height</th><th>Peers</th><th>Latency</th><th>Propagation</th><th>Version</th><th>Location</th></tr>
                ${rows}
            </table>
            </div>
            <div class="net-note">What each node reports about itself, signed by its operator's key. Latency is the round trip of its report to this explorer; propagation is how long after the first reporting node it applied its newest block.</div>` : '';
    return `<div class="card">
            <h3>Nodes</h3>
            <div class="net-map"><img src="world.svg" alt="World map"><svg class="net-map-dots" viewBox="0 0 360 150" role="img">${dots}</svg></div>
            <div class="net-note">${esc(note)}</div>
            ${table}
        </div>`;
}

function chartCard(title, figure, svg) {
    return `<div class="net-chart-card"><div class="net-chart-head"><span class="stat-label">${esc(title)}</span><span class="net-chart-figure">${esc(figure)}</span></div>${svg}</div>`;
}

async function renderNetwork(first) {
    const c = document.getElementById('content');
    if (first) c.innerHTML = '<div class="loading">Loading network…</div>';
    let n;
    try {
        n = await api('/api/network');
    } catch (e) {
        if (first) c.innerHTML = '<div class="error-msg">Failed to load: ' + esc(e.message) + '</div>';
        return;
    }
    // Another view may have been opened while the request was under way.
    if (!(window.location.hash || '').startsWith('#/network')) return;

    const blocks = n.blocks || [];
    const target = Number(n.targetBlockTime) || 10;
    const producers = n.producers || [];
    const active = producers.filter(p => p.blocks > 0).length;
    const counted = blocks.filter(b => b.height > 0).length;
    const attesters = n.attesters || [];
    netClockSkew = (Number(n.serverTime) || Date.now() / 1000) - Date.now() / 1000;
    netBestTime = Number(n.best && n.best.timestamp) || 0;
    const last = blocks.length ? blocks[blocks.length - 1] : {};
    const txMax = Math.max(0, ...blocks.map(b => b.txCount || 0));

    c.innerHTML = `
        <div class="card">
            <h3>Network</h3>
            <div class="stats-grid">
                <div class="stat-item"><div class="stat-label">Best block</div>
                    <div class="stat-value accent"><a href="#/block/${esc(n.best.height)}">#${esc(n.best.height)}</a></div></div>
                <div class="stat-item"><div class="stat-label">Last block</div>
                    <div class="stat-value" id="net-age" data-target="${esc(target)}">-</div></div>
                <div class="stat-item"><div class="stat-label">Avg block time</div>
                    <div class="stat-value pace-${paceClass(n.avgBlockTime, target / 1.5)}">${(Number(n.avgBlockTime) || 0).toFixed(1)} s</div></div>
                <div class="stat-item"><div class="stat-label">Difficulty</div>
                    <div class="stat-value">${esc(n.best.difficulty)}</div></div>
                <div class="stat-item"><div class="stat-label">Producing accounts</div>
                    <div class="stat-value">${esc(active)} <span class="stat-of">of ${esc(producers.length)}</span></div></div>
                <div class="stat-item"><div class="stat-label">Pending TXs</div>
                    <div class="stat-value">${esc(n.transactionsPending || 0)}</div></div>
                <div class="stat-item"><div class="stat-label">Attestations / block</div>
                    <div class="stat-value">${(Number(n.avgAttestations) || 0).toFixed(1)}</div></div>
                <div class="stat-item"><div class="stat-label">Total staked</div>
                    <div class="stat-value accent">${n.totalStaked ? formatAmount(n.totalStaked) : '-'}</div></div>
                <div class="stat-item"><div class="stat-label">Supply</div>
                    <div class="stat-value">${n.supply ? fmt2(n.supply) : '-'}</div></div>
                <div class="stat-item"><div class="stat-label">Node</div>
                    <div class="stat-value pace-${n.syncing ? 'warn' : 'good'}">${n.syncing ? 'Syncing' : 'In sync'}</div></div>
            </div>
            <div class="net-note">Last ${esc(blocks.length)} blocks, target block time ${esc(target)} s.</div>
        </div>
        <div class="net-charts">
            ${chartCard('Block time', (last.blockTime || 0) + ' s',
                barChart(blocks, b => b.blockTime, b => 'pace-' + paceClass(b.blockTime, target), b => '#' + b.height + ': ' + (b.blockTime ? b.blockTime + ' s' : 'time not known')))}
            ${chartCard('Difficulty', String(last.difficulty || 0),
                barChart(blocks, b => b.difficulty, () => 'plain', b => '#' + b.height + ': difficulty ' + b.difficulty, true))}
            ${chartCard('Transactions', txMax ? 'max ' + txMax : 'none',
                barChart(blocks, b => b.txCount, () => 'accent', b => '#' + b.height + ': ' + b.txCount + ' tx'))}
            ${chartCard('Attestations', String(last.attestations || 0),
                barChart(blocks, b => b.attestations, () => 'plain', b => '#' + b.height + ': ' + b.attestations + ' attestations, ' + b.oracleProofs + ' oracle proofs'))}
        </div>
        ${nodeMap(producers, n.best.height)}
        <div class="card">
            <h3>Block producers</h3>
            <div class="table-scroll">
            <table class="net-table">
                <tr><th></th><th>Account</th><th>Operator</th><th>Stake</th><th>Stakers</th><th>Blocks</th><th>Share</th><th>Last block</th><th>Seen</th></tr>
                ${producers.filter(p => p.blocks > 0 || p.totalStaked > 0).map(p => {
                    const age = p.lastTime ? Math.max(0, netNow() - p.lastTime) : -1;
                    // An account with share s of the blocks is expected about every target/s seconds.
                    const expect = p.blocks > 0 && counted > 0 ? target * counted / p.blocks : target;
                    const cls = p.blocks > 0 ? paceClass(age, expect * 1.5) : 'none';
                    return `<tr>
                        <td><span class="dot pace-${cls}" title="${p.blocks > 0 ? 'produced in this window' : 'no block in this window'}"></span></td>
                        <td><a href="#/validators/${esc(p.id)}">${esc(p.id)}</a>${p.isOperational || !p.totalStaked ? '' : ' <span class="badge">not operational</span>'}</td>
                        <td class="mono">${p.operatorHex && !/^0+$/.test(p.operatorHex) ? `<a class="truncate" href="#/account/${esc(p.operatorHex)}">${esc(truncHash(p.operator, 8))}</a>` : '-'}</td>
                        <td>${p.totalStaked ? formatAmount(p.totalStaked) : '-'}</td>
                        <td>${esc(p.stakerCount || 0)}</td>
                        <td>${esc(p.blocks || 0)}</td>
                        <td><progress class="share" max="${esc(Math.max(1, counted))}" value="${esc(p.blocks || 0)}"></progress> ${counted ? (100 * (p.blocks || 0) / counted).toFixed(0) : 0}%</td>
                        <td>${p.lastHeight ? `<a href="#/block/${esc(p.lastHeight)}">${esc(p.lastHeight)}</a>` : '-'}</td>
                        <td class="pace-${cls}">${age >= 0 ? ageText(age) + ' ago' : 'not in this window'}</td>
                    </tr>`;
                }).join('')}
            </table>
            </div>
            <div class="net-note">Taken from the blocks this explorer's node stores: an account's blocks and share among the last blocks, and when its last block was made.</div>
        </div>
        <div class="card">
            <h3>Attesters</h3>
            ${attesters.length ? `<div class="table-scroll">
            <table class="net-table">
                <tr><th>#</th><th>Account</th><th>Operator</th><th>Stake</th><th>Stakers</th><th>Blocks attested</th><th>Last</th></tr>
                ${attesters.map((a, i) => `<tr>
                        <td>${esc(i + 1)}</td>
                        <td><a href="#/validators/${esc(a.id)}">${esc(a.id)}</a></td>
                        <td class="mono">${a.operatorHex && !/^0+$/.test(a.operatorHex) ? `<a class="truncate" href="#/account/${esc(a.operatorHex)}">${esc(truncHash(a.operator, 8))}</a>` : '-'}</td>
                        <td>${a.totalStaked ? formatAmount(a.totalStaked) : '-'}</td>
                        <td>${esc(a.stakerCount || 0)}</td>
                        <td><progress class="share" max="${esc(Math.max(1, counted))}" value="${esc(a.attested || 0)}"></progress> ${esc(a.attested || 0)} of ${esc(counted)}</td>
                        <td><a href="#/block/${esc(a.lastHeight)}">${esc(a.lastHeight)}</a></td>
                    </tr>`).join('')}
            </table>
            </div>` : '<div class="net-note">No attestations in the last blocks yet.</div>'}
            <div class="net-note">Accounts that confirmed blocks among the last ${esc(counted)}, most first. An operator needs 1,000 QWD staked: <a href="https://qwid.org/operator.html" target="_blank" rel="noopener">become an operator</a>.</div>
        </div>
    `;
    tickAge();
}


// --- Router ---

function setActiveNav(id) {
    document.querySelectorAll('.nav a').forEach(a => a.classList.remove('active'));
    const el = document.getElementById(id);
    if (el) el.classList.add('active');
}

function route() {
    if (refreshTimer) { clearInterval(refreshTimer); refreshTimer = null; }
    if (ageTimer) { clearInterval(ageTimer); ageTimer = null; }
    const hash = window.location.hash || '#/';
    const parts = hash.split('/').filter(Boolean);
    const path = parts[0] || '#';

    if (hash === '#/' || hash === '#' || hash === '') {
        setActiveNav('nav-dashboard');
        renderDashboard();
        refreshTimer = setInterval(renderDashboard, 10000);
    } else if (path === '#' && parts[1] === 'network') {
        setActiveNav('nav-network');
        renderNetwork(true);
        refreshTimer = setInterval(() => renderNetwork(false), 5000);
        ageTimer = setInterval(tickAge, 1000);
    } else if (path === '#' && parts[1] === 'blocks') {
        setActiveNav('nav-blocks');
        blocksPage = null;
        renderBlocks();
    } else if (path === '#' && parts[1] === 'validators') {
        setActiveNav('nav-validators');
        if (parts[2]) renderValidatorStakers(parts[2], parts[3] || "");
        else renderValidators();
    } else if (path === '#' && parts[1] === 'block') {
        setActiveNav('');
        renderBlock(parts[2]);
    } else if (path === '#' && parts[1] === 'tx') {
        setActiveNav('');
        renderTx(parts[2]);
    } else if (path === '#' && parts[1] === 'account') {
        setActiveNav('');
        renderAccount(parts[2]);
    } else if (path === '#' && parts[1] === 'search') {
        setActiveNav('');
        renderSearch(decodeURIComponent(parts[2]));
    } else {
        setActiveNav('nav-dashboard');
        renderDashboard();
        refreshTimer = setInterval(renderDashboard, 10000);
    }
}

// --- Event wiring ---
//
// Everything below used to be onclick="" / onkeydown="" attributes in the
// markup. They were moved here because inline handlers cannot be permitted by
// any Content-Security-Policy worth setting: allowing them requires
// script-src 'unsafe-inline', which also re-permits every injected <script>.
//
// Navigation links generated by the views are now plain <a href="#/…">, which
// the router already handles via hashchange — and which, unlike an onclick
// handler, can be opened in a new tab or middle-clicked. Only the controls that
// cannot be expressed as a link carry a data attribute and are handled here by
// delegation, so they keep working across re-renders.

document.getElementById('searchBtn').addEventListener('click', doSearch);
document.getElementById('searchInput').addEventListener('keydown', e => {
    if (e.key === 'Enter') doSearch();
});

document.getElementById('content').addEventListener('click', e => {
    const nav = e.target.closest('[data-nav]');
    if (nav) { navigate(nav.dataset.nav); return; }

    const pager = e.target.closest('[data-page]');
    if (pager) {
        const p = pager.dataset.page;
        blocksPage = (p === 'latest') ? null : parseInt(p, 10);
        renderBlocks();
    }
});

window.addEventListener('hashchange', route);
window.addEventListener('load', route);
