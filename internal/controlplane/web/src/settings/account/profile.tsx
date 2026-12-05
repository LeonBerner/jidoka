import { Avatar } from "@/components/ui/avatar";
import { Badge } from "@/components/ui/badge";
import { Code } from "@/components/ui/code";
import { Description, DescriptionList } from "@/components/ui/description-list";
import { Panel, PanelSection } from "@/components/ui/panel";
import type { GetMeResponse } from "../../gen/jidoka/v1/identity_pb";
import { displayRole, signedInProfile, signedInToken } from "../people";

// Profile is who this browser is signed in as: a GitHub account, or a
// workspace token, and the role either one has.
export function Profile({ me }: { me?: GetMeResponse }) {
  const user = signedInProfile(me);
  const token = signedInToken(me);
  const name = user ? user.name || user.githubLogin : token || "Signed-in session";
  return <Panel title="Profile" data-account-profile>
    <PanelSection className="flex-row items-start gap-4">
      <Avatar src={user?.avatarUrl} name={name} size="md" />
      <DescriptionList label="Profile" className="min-w-0 flex-1">
        {user
          ? <>
            <Description term="Name">{name}</Description>
            <Description term="GitHub">@{user.githubLogin}</Description>
            {user.email && <Description term="Email"><span className="break-words">{user.email}</span></Description>}
          </>
          : <Description term="Token"><Code>{token}</Code></Description>}
        <Description term="Role"><Badge>{displayRole(me?.role)}</Badge></Description>
      </DescriptionList>
    </PanelSection>
  </Panel>;
}
