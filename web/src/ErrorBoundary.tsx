import { Component, type ReactNode } from "react";

// ErrorBoundary 渲染期异常兜底：任何组件抛错（如数据异常）只显示错误卡片，
// 不再卸载整棵树导致白屏。
export class ErrorBoundary extends Component<
  { children: ReactNode },
  { err: Error | null }
> {
  state = { err: null as Error | null };

  static getDerivedStateFromError(err: Error) {
    return { err };
  }

  componentDidCatch(err: Error) {
    console.error("渲染异常:", err);
  }

  render() {
    if (this.state.err) {
      return (
        <div style={{ padding: 32, color: "#a33", fontSize: 14 }}>
          页面渲染出错，请刷新重试。
          <br />
          <span style={{ color: "#999", fontSize: 12 }}>{String(this.state.err)}</span>
        </div>
      );
    }
    return this.props.children;
  }
}
