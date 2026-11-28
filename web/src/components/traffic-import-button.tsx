"use client";

import * as React from "react";

import { Loader2Icon, UploadIcon } from "lucide-react";
import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { api } from "@/lib/api";

export function TrafficImportButton({ onImported }: { onImported: () => void }) {
  const [open, setOpen] = React.useState(false);
  const [file, setFile] = React.useState<File | null>(null);
  const [busy, setBusy] = React.useState(false);
  const fileId = React.useId();

  const importFile = async () => {
    if (!file || busy) return;
    if (file.size === 0 || file.size > 32 * 1024 * 1024) {
      toast.error("请选择非空、且不超过 32 MiB 的抓包文件");
      return;
    }
    setBusy(true);
    try {
      const result = await api.trafficImport(file);
      toast.success(
        `新增 ${result.imported} 组，已有 ${result.existing} 组；${result.incomplete} 条仅请求记录未计为完整报文`,
      );
      setOpen(false);
      setFile(null);
      onImported();
    } catch (error) {
      toast.error(`导入失败：${(error as Error).message}`);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog
      open={open}
      onOpenChange={(value) => {
        if (busy) return;
        setOpen(value);
        if (!value) setFile(null);
      }}
    >
      <DialogTrigger asChild>
        <Button variant="outline" size="sm" className="h-8">
          <UploadIcon className="size-3.5" />
          导入抓包
        </Button>
      </DialogTrigger>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>导入外部抓包证据</DialogTitle>
          <DialogDescription>
            选择作用域抓包导出的 NDJSON 文件（请求、响应为 base64），最大 32
            MiB。仅离线入库，不重放请求，也不自动创建漏洞。
          </DialogDescription>
        </DialogHeader>
        <div className="space-y-2">
          <Label htmlFor={fileId}>抓包文件</Label>
          <Input
            id={fileId}
            type="file"
            accept=".ndjson,.jsonl,application/x-ndjson"
            disabled={busy}
            onChange={(event) => setFile(event.target.files?.[0] ?? null)}
          />
          <p className="text-xs text-muted-foreground">
            报文可能包含 Cookie、令牌和个人信息，请仅导入有权处理的数据。原始字节与来源 SHA-256
            会保留；缺少响应的记录不会冒充完整往来。
          </p>
        </div>
        <DialogFooter>
          <Button variant="outline" disabled={busy} onClick={() => setOpen(false)}>
            取消
          </Button>
          <Button disabled={!file || busy} onClick={importFile}>
            {busy && <Loader2Icon className="size-4 animate-spin" />}
            {busy ? "正在导入…" : "导入证据"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
