import { Component, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Mark } from "@hermesh/ui";

/**
 * Catches an error that escapes every page, so the window shows it and offers
 * a reload instead of going blank (React unmounts the whole tree otherwise).
 */
export class RootBoundary extends Component<{ children: ReactNode }, { error: Error | null }> {
  override state: { error: Error | null } = { error: null };
  static getDerivedStateFromError(error: unknown) {
    return { error: error instanceof Error ? error : new Error(String(error)) };
  }
  override render() {
    return this.state.error ? <Stopped error={this.state.error} /> : this.props.children;
  }
}

function Stopped({ error }: { error: Error }) {
  const { t } = useTranslation("common");
  return (
    <div className="empty drag" role="alert" style={{ height: "100%" }}>
      <Mark size={40} />
      <b>{t("crash.title")}</b>
      <span className="mono sel-text">{error.message}</span>
      <button className="btn primary" onClick={() => location.reload()}>{t("crash.reload")}</button>
    </div>
  );
}
