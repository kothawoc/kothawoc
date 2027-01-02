# run.sh SCREEN LANGUAGE: starts Thunderbird in the container
export DISPLAY=:$1 HOME=/home/u/$2; mkdir -p $HOME/p; cd $HOME
Xvfb :$1 -screen 0 1100x980x24 >/dev/null 2>&1 & sleep 1; openbox >/dev/null 2>&1 &
cat >$HOME/p/user.js <<J
user_pref("intl.locale.requested","$2");
user_pref("network.manage-offline-status",false);
user_pref("offline.autoDetect",false);
user_pref("datareporting.policy.bypassNotification",true);
user_pref("mailnews.start_page.enabled",false);
user_pref("marionette.port",$((2800+$1)));
user_pref("extensions.autoDisableScopes",0);
user_pref("app.donation.eoy.version.viewed",99);
J
exec dbus-run-session -- thunderbird --marionette -remote-allow-system-access --profile $HOME/p >$HOME/log 2>&1
