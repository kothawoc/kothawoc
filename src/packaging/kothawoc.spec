# For scripts/package.sh, which builds first and gives the two values below.
Name: kothawoc
Version: %{version_}
Release: 1%{?dist}
Summary: Keep your own devices in step without anybody's server
License: MIT AND Apache-2.0 AND BSD-2-Clause AND BSD-3-Clause AND ISC AND MPL-2.0
URL: https://kothawoc.github.io
Requires: qt6-qtdeclarative, qt6-qtsvg, hicolor-icon-theme
Recommends: qt6-qtmultimedia, qt6-qtwayland, qt6-qttranslations, xdg-desktop-portal, xdg-user-dirs
# A library of its own, which nothing else uses.
%global __provides_exclude ^libkothawoc
%global __requires_exclude ^libkothawoc
%global debug_package %{nil}

%description
Calendars, contacts, mail, notes and files are the same on all your devices,
which reach each other over Tor, or directly on a local network. They also
share clipboard, notifications, calls, sound, screen, mouse and keyboard.

Mail and calendar programs use it through the ordinary protocols.

%install
make -s -C %{source} install DESTDIR=%{buildroot} PREFIX=/usr
mkdir -p %{buildroot}%{_userunitdir}
mv %{buildroot}/usr/share/systemd/user/* %{buildroot}%{_userunitdir}/
rm -r %{buildroot}/usr/share/systemd
strip --strip-unneeded %{buildroot}/usr/lib/kothawoc/*

%files
/usr/bin/*
/usr/lib/kothawoc
%{_userunitdir}/kothawoc.service
/usr/share/applications/kothawoc.desktop
/usr/share/icons/hicolor/scalable/apps/kothawoc.svg
%doc /usr/share/doc/kothawoc/README.md
%license /usr/share/doc/kothawoc/LICENSES
