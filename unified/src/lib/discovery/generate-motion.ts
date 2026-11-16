import { execFile } from "child_process";
import { readFile, unlink } from "fs/promises";
import { join } from "path";
import { tmpdir } from "os";
import { randomUUID } from "crypto";
import type { MotionSections } from "./opposing-analysis";

export interface MotionInput {
  county: string | null;
  caseNumber: string | null;
  clientName: string;
  clientRole: string | null;
  opposingName: string | null;
  opposingRole: string | null;
  /** Petitioner/Plaintiff sits on top of the caption. */
  clientOnTop: boolean;
  firm: { name: string; attorney: string; barNumber: string; address: string; phone: string; fax: string | null; email: string };
  documentTitle: string;
  discoveryType: string;
  deficiencies: MotionSections["deficiencies"];
  objections: MotionSections["objections"];
}

interface MotionOutput {
  buffer: Buffer;
  filename: string;
}

const SCRIPT_PATH = join(process.cwd(), "src/lib/discovery/generate-motion.py");

export async function generateMotionToCompel(input: MotionInput): Promise<MotionOutput> {
  const outputPath = join(tmpdir(), `motion-${randomUUID()}.docx`);

  const templatePath = join(process.cwd(), "templates/motion-to-compel.docx");

  const payload = JSON.stringify({
    ...input,
    outputPath,
    templatePath,
  });

  await new Promise<void>((resolve, reject) => {
    const proc = execFile("python3", [SCRIPT_PATH], { timeout: 30000 }, (err, stdout, stderr) => {
      if (err) {
        reject(new Error(`Motion generation failed: ${stderr || err.message}`));
        return;
      }
      try {
        const result = JSON.parse(stdout);
        if (!result.success) {
          reject(new Error("Motion generation returned failure"));
          return;
        }
        resolve();
      } catch {
        reject(new Error(`Invalid output from motion generator: ${stdout}`));
      }
    });
    proc.stdin?.write(payload);
    proc.stdin?.end();
  });

  const buffer = await readFile(outputPath);

  // Clean up temp file
  unlink(outputPath).catch(() => {});

  const safeCase = (input.caseNumber ?? "").replace(/[^a-zA-Z0-9-]/g, "_") || "draft";
  const filename = `Motion_to_Compel_${safeCase}.docx`;

  return { buffer, filename };
}
