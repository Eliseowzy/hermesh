import { useState } from "react";
import { useTranslation } from "react-i18next";
import { PageTop } from "../components";
import { useHer } from "../her";
import { Icon } from "../icons";
import { ChatGptConnection } from "./ChatGpt";
import { OpenCodeGoConnection } from "./OpenCodeGo";
import { AddProvider, KeyRow, TokenPlanSection } from "./providers";

// Models: where this environment's models come
// from, as grouped lists. Each row says only what it is, its state, and the one thing to do
// with it.

export function ModelsPage() {
  const { t } = useTranslation("settings");
  const { t: tc } = useTranslation();
  const { models } = useHer();
  const [adding, setAdding] = useState(false);
  // Providers with a key from somewhere, and every service added by its address (a local one takes
  // no key); the built-in keyless Ollama needs nothing.
  const keyed = (models?.providers ?? []).filter((p) => p.custom || (!p.plan && p.auth === "api_key" && p.credential !== "missing"));
  return (
    <>
      <PageTop title={tc("nav.models")} />
      <div className="set-body">
        <div className="form models">
          <section>
            <h3 className="fhead">{t("models.subscription")}</h3>
            <div className="fgroup">
              <ChatGptConnection />
              <OpenCodeGoConnection />
            </div>
            <p className="set-note">{t("models.subscriptionNote")}</p>
          </section>
          <TokenPlanSection />
          <section>
            <h3 className="fhead">{t("models.api")}</h3>
            <div className="fgroup">
              {keyed.map((p) => (
                <KeyRow key={p.id} p={p} />
              ))}
              <button className="frow mrow-add" disabled={!models} onClick={() => setAdding(true)}>
                <Icon name="plus" />
                {t("models.add")}
              </button>
            </div>
          </section>
        </div>
      </div>
      {adding && <AddProvider skip={keyed.map((p) => p.id)} onClose={() => setAdding(false)} />}
    </>
  );
}
