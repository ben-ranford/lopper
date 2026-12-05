import type { LopperFeatureOperation } from "./featureCapabilities";
import type { LopperLanguage } from "./languageConfiguration";

export interface AnalysisFeatureOptions {
  runtimeTracePath?: string;
  runtimeTestCommand?: string;
  baselinePath?: string;
  baselineStorePath?: string;
  baselineKey?: string;
  baselineLabel?: string;
  saveBaseline?: boolean;
}

type AnalysisPurpose = "primary" | "export" | "apply" | "focused";

export interface AnalysisFeaturePolicy {
  args: string[];
  operations: LopperFeatureOperation[];
  sideEffecting: boolean;
}

export function analysisOptionPolicy(
  options: AnalysisFeatureOptions,
  purpose: AnalysisPurpose,
  language: LopperLanguage,
): AnalysisFeaturePolicy {
  const allowsOneShotOptions = purpose !== "focused";
  const runtimeTracePath = options.runtimeTracePath?.trim();
  const runtimeTestCommand = allowsOneShotOptions ? options.runtimeTestCommand?.trim() : undefined;
  const saveBaseline = allowsOneShotOptions && options.saveBaseline === true;
  const values = [
    ["--runtime-trace", runtimeTracePath],
    ["--runtime-test-command", runtimeTestCommand],
    ["--baseline", options.baselinePath?.trim()],
    ["--baseline-store", options.baselineStorePath?.trim()],
    ["--baseline-key", options.baselineKey?.trim()],
    ["--baseline-label", options.baselineLabel?.trim()],
  ] as const;
  const args = values.flatMap(([flag, value]) => value ? [flag, value] : []);
  if (saveBaseline) {
    args.push("--save-baseline");
  }

  const operations: LopperFeatureOperation[] = [];
  if (language === "python" && (runtimeTracePath || runtimeTestCommand)) {
    operations.push("python-runtime");
  }
  if (runtimeTestCommand) {
    operations.push("runtime-test");
  }
  return { args, operations, sideEffecting: Boolean(runtimeTestCommand) || saveBaseline };
}
