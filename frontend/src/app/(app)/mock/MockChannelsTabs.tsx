"use client";

import * as React from "react";
import { MessageSquare, Mail, FileText, AtSign, GitMerge } from "lucide-react";

import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";

import { WhatsAppMock } from "./WhatsAppMock";
import { EmailMock } from "./EmailMock";
import { RbiCmsMock } from "./RbiCmsMock";
import { TwitterMock } from "./TwitterMock";
import { ScenariosMock } from "./ScenariosMock";

export function MockChannelsTabs() {
  return (
    <Tabs defaultValue="whatsapp" className="space-y-4">
      <TabsList className="w-full justify-start overflow-x-auto">
        <TabsTrigger value="whatsapp">
          <MessageSquare className="h-3.5 w-3.5" />
          WhatsApp
        </TabsTrigger>
        <TabsTrigger value="email">
          <Mail className="h-3.5 w-3.5" />
          Email
        </TabsTrigger>
        <TabsTrigger value="rbi_cms">
          <FileText className="h-3.5 w-3.5" />
          RBI CMS
        </TabsTrigger>
        <TabsTrigger value="twitter">
          <AtSign className="h-3.5 w-3.5" />
          Twitter DM
        </TabsTrigger>
        <TabsTrigger value="scenarios">
          <GitMerge className="h-3.5 w-3.5" />
          Scenarios
        </TabsTrigger>
      </TabsList>

      <TabsContent value="whatsapp">
        <ChannelCard
          title="WhatsApp Business Cloud API"
          subtitle="Customer messages your test number. Adapter dedups on wamid."
          accent="bg-[#25D366]/10 text-[#075E54]"
        >
          <WhatsAppMock />
        </ChannelCard>
      </TabsContent>

      <TabsContent value="email">
        <ChannelCard
          title="Inbound email (provider webhook)"
          subtitle="Provider-agnostic JSON; same shape SendGrid / Postmark inbound parse delivers."
          accent="bg-blue-500/10 text-blue-600"
        >
          <EmailMock />
        </ChannelCard>
      </TabsContent>

      <TabsContent value="rbi_cms">
        <ChannelCard
          title="RBI CMS portal intake"
          subtitle="Regulatory channel — forces rbi_reportable=YES on the resulting ticket."
          accent="bg-amber-500/10 text-amber-700"
        >
          <RbiCmsMock />
        </ChannelCard>
      </TabsContent>

      <TabsContent value="twitter">
        <ChannelCard
          title="Twitter / X DM (Account Activity API)"
          subtitle="Adapter speaks the AAA webhook payload shape."
          accent="bg-sky-500/10 text-sky-700"
        >
          <TwitterMock />
        </ChannelCard>
      </TabsContent>

      <TabsContent value="scenarios">
        <Card>
          <CardHeader className="pb-3">
            <CardTitle className="text-sm">Dedup &amp; grouping scenarios</CardTitle>
            <p className="mt-0.5 text-2xs text-muted-foreground">
              Multi-message sequences that exercise merge, child-ticket, and
              surge-incident behaviour through the live pipeline.
            </p>
          </CardHeader>
          <CardContent className="pt-0">
            <ScenariosMock />
          </CardContent>
        </Card>
      </TabsContent>
    </Tabs>
  );
}

function ChannelCard({
  title,
  subtitle,
  accent,
  children,
}: {
  title: string;
  subtitle: string;
  accent: string;
  children: React.ReactNode;
}) {
  return (
    <Card>
      <CardHeader className="pb-3">
        <div className="flex items-start justify-between gap-3">
          <div>
            <CardTitle className="text-sm">{title}</CardTitle>
            <p className="mt-0.5 text-2xs text-muted-foreground">{subtitle}</p>
          </div>
          <span
            className={`rounded-md px-2 py-0.5 text-2xs font-medium uppercase tracking-wider ${accent}`}
          >
            mock
          </span>
        </div>
      </CardHeader>
      <CardContent className="pt-0">{children}</CardContent>
    </Card>
  );
}
