export default function About() {
  return (
    <section className="panel">
      <h2 className="panel__header">About SmartProxy</h2>
      <div className="panel__body">
        <p>© Mario Studio 2026–2028</p>
        <h3>Quick start</h3>
        <ol>
          <li>
            Set the system HTTP and HTTPS proxy to <code>127.0.0.1:17890</code>.
            Apps with their own SOCKS5 settings can use the port in General. Use
            remote DNS to let SmartProxy see the domain.
          </li>
          <li>
            Hybrid compares DNS and TCP setup times across available exits.
            GFWList sites prefer VPN exits and can fall back to the system
            route. For a specific site, open Interface Rules, choose an exit and
            save. Changes apply to new connections.
          </li>
          <li>
            For apps that need the physical network, enable HTTP 17891 in
            General and set their HTTP proxy to <code>127.0.0.1:17891</code>.
          </li>
          <li>
            Check Connections and Network Quality for slow or failed requests.
            On desktop, Diagnostics can compare a Chrome report with proxy
            history. Review the selected data before sending it to OpenAI.
          </li>
        </ol>
        <h3>Third-party open source</h3>
        <p>
          <a
            href="https://github.com/gfwlist/gfwlist"
            target="_blank"
            rel="noreferrer"
          >
            GFWList
          </a>{" "}
          · GFWList contributors ·{" "}
          <a href="/licenses/LGPL-2.1.txt" target="_blank" rel="noreferrer">
            GNU LGPL 2.1
          </a>
        </p>
        <p>
          SmartProxy includes a rule list from the project and checks for
          updates automatically.{" "}
          <a href="/licenses/gfwlist.txt" download>
            Download the bundled list
          </a>
          .
        </p>
      </div>
    </section>
  );
}
