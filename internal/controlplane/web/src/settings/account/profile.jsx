import React from "react";
import { Avatar } from "@/components/ui/avatar";
import { Badge } from "@/components/ui/badge";
import { Code } from "@/components/ui/code";
import { Description, DescriptionList } from "@/components/ui/description-list";
import { Panel, PanelSection } from "@/components/ui/panel";
import { displayRole } from "../people.js";

// Profile is who this browser is signed in as: a GitHub account, or a
// workspace token, and the role either one has.
export function Profile({ me }) {
  const user = me?.user;
  const name = user ? user.name || user.github_login : me?.token_name || "Signed-in session";
  return <Panel title="Profile" data-account-profile>
    <PanelSection className="flex-row items-start gap-4">
      <Avatar src={user?.avatar_url} name={name} size="md" />
      <DescriptionList label="Profile" className="min-w-0 flex-1">
        {user
          ? <>
            <Description term="Name">{name}</Description>
            <Description term="GitHub">@{user.github_login}</Description>
            {user.email && <Description term="Email"><span className="break-words">{user.email}</span></Description>}
          </>
          : <Description term="Token"><Code>{me?.token_name}</Code></Description>}
        <Description term="Role"><Badge>{displayRole(me?.role)}</Badge></Description>
      </DescriptionList>
    </PanelSection>
  </Panel>;
}
